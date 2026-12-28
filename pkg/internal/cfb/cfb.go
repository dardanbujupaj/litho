package cfb

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Signature opens every compound file (MS-CFB, 2.2, Header Signature).
var Signature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// The special sector numbers of MS-CFB, 2.1.
const (
	maxRegSect    = 0xFFFFFFFA
	endOfChain    = 0xFFFFFFFE
	freeSect      = 0xFFFFFFFF
	noStream      = 0xFFFFFFFF
	headerBytes   = 512
	dirEntryBytes = 128
	// headerDIFAT is the number of DIFAT entries the header holds
	// (MS-CFB, 2.2).
	headerDIFAT = 109
)

// The object types of a directory entry (MS-CFB, 2.6.1).
const (
	typeStorage = 1
	typeStream  = 2
	typeRoot    = 5
)

// dirEntryCost is what a directory entry costs: a dirEntry and its name. A
// binary Word or Excel file holds a few dozen, an Outlook message about
// sixty, and thirty for each file it carries; MS-CFB, 2.6 bounds the
// directory by the sector count alone.
const dirEntryCost = 96

// maxSectors caps the sectors of a file at 2^30, 512 GiB of the smallest ones.
// An Outlook message or an Office document holds a few million at most. Anti-DoS
// guard, not spec-mandated: MS-CFB, 2.1 numbers four times as many, whose counts
// would not fit an int of 32 bits.
const maxSectors = 1 << 30

// File is a compound file read into its allocation tables and directory: up
// to a sixteenth of the file's size, and its entries. The bytes of the streams
// stay in the file until they are read.
type File struct {
	at         io.ReaderAt
	size       int64
	major      uint16
	sectorSize int
	miniSize   int
	miniCutoff uint64
	nSectors   int
	fat        []uint32
	miniFAT    []uint32
	dir        []dirEntry
	// miniChain lists the sectors of the mini stream, of miniBytes bytes.
	miniChain []uint32
	miniBytes uint64
	// taken marks the directory entries a [Storage] holds: each belongs to
	// one, however the links of a hostile file cross.
	taken []bool
}

// dirEntry is the part of a directory entry (MS-CFB, 2.6) the reader
// uses.
type dirEntry struct {
	name               string
	objType            byte
	left, right, child uint32
	start              uint32
	size               uint64
}

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: compound file: %s", office.ErrMalformed, fmt.Sprintf(format, args...))
}

// Read reads the header, the FAT through the DIFAT, the directory and the
// mini FAT of a compound file of size bytes (MS-CFB, 2.2 to 2.6). Every sector
// number is checked against the file's sector count and every chain against
// cycles, so a hostile file fails with office.ErrMalformed. The File reads at
// for as long as its streams are read.
func Read(ctx context.Context, at io.ReaderAt, size int64) (*File, error) {
	f := &File{at: at, size: size}
	h := make([]byte, headerBytes)
	if size < headerBytes {
		return nil, malformed("no compound file header")
	}
	if err := f.readAt(h, 0); err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(h, Signature) {
		return nil, malformed("no compound file header")
	}
	le := binary.LittleEndian
	f.major = le.Uint16(h[0x1A:])
	// MS-CFB, 2.2: Byte Order is 0xFFFE; the sector shift is 9 in version 3
	// and 12 in version 4; the mini sector shift is 6.
	if le.Uint16(h[0x1C:]) != 0xFFFE {
		return nil, malformed("byte order mark %#x", le.Uint16(h[0x1C:]))
	}
	shift, miniShift := le.Uint16(h[0x1E:]), le.Uint16(h[0x20:])
	switch {
	case f.major == 3 && shift == 9, f.major == 4 && shift == 12:
	default:
		return nil, malformed("version %d with sector shift %d", f.major, shift)
	}
	if miniShift != 6 {
		return nil, malformed("mini sector shift %d", miniShift)
	}
	f.sectorSize = 1 << shift
	f.miniSize = 1 << miniShift
	// Sector 0 follows the header sector. MS-CFB, 2.2 asks for a file of
	// whole sectors; a short last sector is read as zero-padded, the way
	// LibreOffice's and msoffcrypto-tool's readers do.
	if size <= int64(f.sectorSize) {
		return nil, malformed("no sector after the header")
	}
	sectors := (size - 1) / int64(f.sectorSize)
	if sectors > maxSectors {
		return nil, malformed("%d sectors, past the %d read", sectors, maxSectors)
	}
	f.nSectors = int(sectors) // fits int: at most maxSectors
	nFAT := le.Uint32(h[0x2C:])
	firstDir := le.Uint32(h[0x30:])
	f.miniCutoff = uint64(le.Uint32(h[0x38:]))
	firstMiniFAT, nMiniFAT := le.Uint32(h[0x3C:]), le.Uint32(h[0x40:])
	firstDIFAT, nDIFAT := le.Uint32(h[0x44:]), le.Uint32(h[0x48:])
	// MS-CFB, 2.2: Mini Stream Cutoff Size MUST be 4096.
	if f.miniCutoff != 4096 {
		return nil, malformed("mini stream cutoff %d", f.miniCutoff)
	}
	if int64(nFAT) > int64(f.nSectors) || int64(nDIFAT) > int64(f.nSectors) || int64(nMiniFAT) > int64(f.nSectors) {
		return nil, malformed("table sector counts past the %d sectors of the file", f.nSectors)
	}
	if err := f.readFAT(ctx, h, int(nFAT), firstDIFAT, int(nDIFAT)); err != nil { // fits int: at most nSectors, checked above
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := f.readDirectory(ctx, firstDir); err != nil {
		return nil, err
	}
	root := f.dir[0]
	if root.size > 0 && root.start != endOfChain {
		var err error
		if f.miniChain, err = f.chain(ctx, root.start, f.fat, f.nSectors, f.checkSector); err != nil {
			return nil, fmt.Errorf("reading the mini stream: %w", err)
		}
		if held := uint64(len(f.miniChain)) * uint64(f.sectorSize); root.size > held { //nolint:gosec // a sector size is positive
			return nil, malformed("mini stream of %d bytes in a chain of %d", root.size, held)
		}
		f.miniBytes = root.size
	}
	if nMiniFAT > 0 && firstMiniFAT != endOfChain {
		chain, err := f.chain(ctx, firstMiniFAT, f.fat, f.nSectors, f.checkSector)
		if err != nil {
			return nil, fmt.Errorf("reading the mini FAT: %w", err)
		}
		// No entry past the mini stream's sectors is of a mini sector.
		entries := int64(f.miniBytes/uint64(f.miniSize)) + 1                //nolint:gosec // the chain bounds the mini stream by the file
		most := (4*entries + int64(f.sectorSize) - 1) / int64(f.sectorSize) // sectors
		s := make([]byte, f.sectorSize)
		for _, n := range chain[:min(int64(len(chain)), most)] {
			if err := f.readAt(s, f.sectorAt(n)); err != nil {
				return nil, fmt.Errorf("reading the mini FAT: %w", err)
			}
			for i := 0; i < len(s); i += 4 {
				f.miniFAT = append(f.miniFAT, le.Uint32(s[i:]))
			}
		}
	}
	return f, nil
}

// TableBytes returns what the allocation tables of f hold in memory. The
// directory is charged to the memory budget as it is read.
func (f *File) TableBytes() int64 {
	return 4 * int64(cap(f.fat)+cap(f.miniFAT)+cap(f.miniChain))
}

// readAt fills b with the bytes of the file at off, zeros past its end.
func (f *File) readAt(b []byte, off int64) error {
	n := max(min(int64(len(b)), f.size-off), 0)
	if m, err := f.at.ReadAt(b[:n], off); int64(m) < n {
		return fmt.Errorf("reading a compound file: %w", err)
	}
	clear(b[n:])
	return nil
}

// sectorAt returns where the sector n lies in the file.
func (f *File) sectorAt(n uint32) int64 { return (int64(n) + 1) * int64(f.sectorSize) }

// checkSector fails for a sector past the end of the file.
func (f *File) checkSector(n uint32) error {
	if n > maxRegSect || int64(n) >= int64(f.nSectors) {
		return malformed("sector %d past the %d sectors of the file", n, f.nSectors)
	}
	return nil
}

// checkMiniSector fails for a mini sector past the end of the mini stream
// (MS-CFB, 2.4).
func (f *File) checkMiniSector(n uint32) error {
	if (uint64(n)+1)*uint64(f.miniSize) > f.miniBytes { //nolint:gosec // a sector size is positive
		return malformed("mini sector %d past the mini stream", n)
	}
	return nil
}

// readFAT collects the FAT sector numbers from the DIFAT of the header h and
// the DIFAT chain (MS-CFB, 2.5), then reads the FAT (MS-CFB, 2.3), as far as
// it is of sectors the file has.
func (f *File) readFAT(ctx context.Context, h []byte, nFAT int, firstDIFAT uint32, nDIFAT int) error {
	le := binary.LittleEndian
	locs := make([]uint32, 0, min(nFAT, headerDIFAT))
	for i := 0; i < headerDIFAT && len(locs) < nFAT; i++ {
		locs = append(locs, le.Uint32(h[0x4C+4*i:]))
	}
	s := make([]byte, f.sectorSize)
	perDIFAT := f.sectorSize/4 - 1
	next := firstDIFAT
	for i := 0; len(locs) < nFAT; i++ {
		// A DIFAT chain is linked through each sector's last entry; one
		// longer than its header count is a cycle or a lie.
		if i >= nDIFAT || next == endOfChain || next == freeSect {
			return malformed("DIFAT lists %d of %d FAT sectors", len(locs), nFAT)
		}
		err := f.checkSector(next)
		if err == nil {
			err = f.readAt(s, f.sectorAt(next))
		}
		if err != nil {
			return fmt.Errorf("reading the DIFAT: %w", err)
		}
		for j := 0; j < perDIFAT && len(locs) < nFAT; j++ {
			locs = append(locs, le.Uint32(s[4*j:]))
		}
		next = le.Uint32(s[4*perDIFAT:])
	}
	perFAT := f.sectorSize / 4
	locs = locs[:min(len(locs), (f.nSectors+perFAT-1)/perFAT)]
	f.fat = make([]uint32, 0, len(locs)*perFAT) // fits int: about an entry for each of maxSectors at most
	for i, loc := range locs {
		if i%256 == 255 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		err := f.checkSector(loc)
		if err == nil {
			err = f.readAt(s, f.sectorAt(loc))
		}
		if err != nil {
			return fmt.Errorf("reading FAT sector %d: %w", i, err)
		}
		for j := range perFAT {
			f.fat = append(f.fat, le.Uint32(s[4*j:]))
		}
	}
	return nil
}

// chain returns the sectors of the chain that starts at start in table, each
// one check lets through. A chain that leaves the table, or holds more links
// than there are units to address (limit) and so loops, fails (MS-CFB, 2.3: a
// chain ends with ENDOFCHAIN). It checks ctx every 256 sectors.
func (f *File) chain(ctx context.Context, start uint32, table []uint32, limit int, check func(uint32) error) ([]uint32, error) {
	var out []uint32
	limit = min(limit, len(table))
	for n := start; n != endOfChain; n = table[n] {
		if len(out) >= limit {
			return nil, malformed("sector chain from %d loops", start)
		}
		if len(out)%256 == 255 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if uint64(n) >= uint64(len(table)) {
			return nil, malformed("sector %d outside its allocation table", n)
		}
		if err := check(n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// readDirectory reads the directory chain (MS-CFB, 2.6) and checks that
// entry 0 is the root storage.
func (f *File) readDirectory(ctx context.Context, first uint32) error {
	chain, err := f.chain(ctx, first, f.fat, f.nSectors, f.checkSector)
	if err != nil {
		return fmt.Errorf("reading the directory: %w", err)
	}
	if len(chain) == 0 {
		return malformed("empty directory")
	}
	if err := limits.BudgetFrom(ctx).ChargeUnits(int64(len(chain)), int64(f.sectorSize/dirEntryBytes*dirEntryCost), "a compound file's directory"); err != nil {
		return fmt.Errorf("reading the directory: %w", err)
	}
	le := binary.LittleEndian
	f.dir = make([]dirEntry, 0, len(chain)*(f.sectorSize/dirEntryBytes)) // fits int: the bytes charged for them do
	raw := make([]byte, f.sectorSize)
	for i := range cap(f.dir) {
		at := i % (f.sectorSize / dirEntryBytes)
		if at == 0 {
			if err := f.readAt(raw, f.sectorAt(chain[i/(f.sectorSize/dirEntryBytes)])); err != nil {
				return fmt.Errorf("reading the directory: %w", err)
			}
		}
		e := raw[at*dirEntryBytes : (at+1)*dirEntryBytes]
		// MS-CFB, 2.6.1: the name is UTF-16LE, its length in bytes counts
		// the terminating null and is at most 64.
		nameLen := int(le.Uint16(e[0x40:]))
		if nameLen > 64 || nameLen%2 != 0 {
			nameLen = 0
		}
		units := make([]uint16, 0, nameLen/2)
		for j := 0; j+1 < nameLen; j += 2 {
			if u := le.Uint16(e[j:]); u != 0 {
				units = append(units, u)
			}
		}
		size := le.Uint64(e[0x78:])
		// MS-CFB, 2.6.3: a version 3 reader ignores the high 32 bits of the
		// stream size, which old writers leave uninitialised.
		if f.major == 3 {
			size &= 0xFFFFFFFF
		}
		f.dir = append(f.dir, dirEntry{
			name:    string(utf16.Decode(units)),
			objType: e[0x42],
			left:    le.Uint32(e[0x44:]),
			right:   le.Uint32(e[0x48:]),
			child:   le.Uint32(e[0x4C:]),
			start:   le.Uint32(e[0x74:]),
			size:    size,
		})
	}
	if f.dir[0].objType != typeRoot {
		return malformed("entry 0 is not the root storage")
	}
	return nil
}

// rootChild finds the entry named name among the root storage's children:
// the red-black tree under the root's child link (MS-CFB, 2.6.4), walked
// with every entry visited at most once. Names compare case-insensitively,
// as MS-CFB, 2.6.4 orders them.
func (f *File) rootChild(name string) (dirEntry, bool) {
	seen := make([]bool, len(f.dir))
	stack := []uint32{f.dir[0].child}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == noStream || uint64(id) >= uint64(len(f.dir)) || seen[id] {
			continue
		}
		seen[id] = true
		e := f.dir[id]
		if strings.EqualFold(e.name, name) {
			return e, true
		}
		stack = append(stack, e.left, e.right)
	}
	return dirEntry{}, false
}

// Stream returns the bytes of the root-level stream named name, and false
// when there is none. A stream shorter than the mini stream cutoff lives in
// the mini stream (MS-CFB, 2.4).
func (f *File) Stream(ctx context.Context, name string) ([]byte, bool, error) {
	e, ok := f.rootChild(name)
	if !ok || e.objType != typeStream {
		return nil, false, nil
	}
	b, err := f.read(ctx, e)
	return b, true, err
}

// read returns the bytes of the stream e.
func (f *File) read(ctx context.Context, e dirEntry) ([]byte, error) {
	r, err := f.open(ctx, e)
	if err != nil {
		return nil, err
	}
	b := make([]byte, r.Size()) // at most the file's own size
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("reading stream %s: %w", e.name, err)
	}
	return b, nil
}

// open returns a reader of the stream e, whose chain it has checked.
func (f *File) open(ctx context.Context, e dirEntry) (*io.SectionReader, error) {
	if e.size == 0 {
		return io.NewSectionReader(f.at, 0, 0), nil
	}
	if e.size > uint64(f.size) { //nolint:gosec // a size is not negative
		return nil, malformed("stream %s of %d bytes in a file of %d", e.name, e.size, f.size)
	}
	unit := f.sectorSize
	var chain []uint32
	var err error
	mini := e.size < f.miniCutoff
	if mini {
		unit = f.miniSize
		count := f.miniBytes / uint64(f.miniSize) //nolint:gosec // a sector size is positive
		chain, err = f.chain(ctx, e.start, f.miniFAT, intconv.Clamp(count), f.checkMiniSector)
	} else {
		chain, err = f.chain(ctx, e.start, f.fat, f.nSectors, f.checkSector)
	}
	if err != nil {
		return nil, fmt.Errorf("reading stream %s: %w", e.name, err)
	}
	if held := uint64(len(chain)) * uint64(unit); e.size > held { //nolint:gosec // a sector size is positive
		return nil, malformed("stream %s of %d bytes in a chain of %d", e.name, e.size, held)
	}
	st := &stream{f: f, ctx: ctx}
	size, pos := int64(e.size), int64(0) //nolint:gosec // the file bounds it
	for _, n := range chain {
		if pos >= size {
			break
		}
		at := f.sectorAt(n)
		if mini {
			// The mini sectors of a sector are in it whole.
			in := int64(n) * int64(unit)
			at = f.sectorAt(f.miniChain[in/int64(f.sectorSize)]) + in%int64(f.sectorSize)
		}
		if last := len(st.runs) - 1; last < 0 || st.runs[last].at+pos-st.runs[last].pos != at {
			st.runs = append(st.runs, run{pos: pos, at: at})
		}
		pos += int64(unit)
	}
	return io.NewSectionReader(st, 0, size), nil
}

// run is a stretch of a stream whose bytes follow one another in the file:
// those from pos on lie from at on, up to the next run.
type run struct{ pos, at int64 }

// stream reads the bytes of a chain. Its reads are safe for concurrent use.
type stream struct {
	f    *File
	ctx  context.Context //nolint:containedctx // a stream is read within the call that opened its file
	runs []run
}

func (s *stream) ReadAt(p []byte, off int64) (int, error) {
	i, found := slices.BinarySearchFunc(s.runs, off, func(r run, off int64) int { return cmp.Compare(r.pos, off) })
	if !found {
		i--
	}
	done := 0
	for ; done < len(p); i++ {
		if err := s.ctx.Err(); err != nil {
			return done, err
		}
		r := s.runs[i]
		n := len(p) - done
		if i+1 < len(s.runs) {
			n = int(min(int64(n), s.runs[i+1].pos-off)) // fits int: at most n
		}
		if err := s.f.readAt(p[done:done+n], r.at+off-r.pos); err != nil {
			return done, err
		}
		done += n
		off += int64(n)
	}
	return done, nil
}
