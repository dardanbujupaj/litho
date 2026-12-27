// Package cfbtest writes compound files (MS-CFB) for the tests of the formats
// kept in one, and for the .msg documents `corpus cost` measures.
package cfbtest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
	"unicode/utf16"
)

// The numbers of MS-CFB the writer uses (2.1, 2.2 and 2.6).
const (
	endOfChain    = 0xFFFFFFFE
	freeSect      = 0xFFFFFFFF
	noStream      = 0xFFFFFFFF
	dirEntryBytes = 128
	headerDIFAT   = 109
	typeStorage   = 1
	typeStream    = 2
	typeRoot      = 5
)

// Entry is a stream, or a storage when Entries is not nil.
type Entry struct {
	Name    string
	Data    []byte
	Entries []Entry
}

// linked is an entry with its links in the directory.
type linked struct {
	Entry
	next, child uint32
}

// flatten returns entries and what they hold in the order of the
// directory, the first of them its entry number first.
func flatten(entries []Entry, first int) []linked {
	var out []linked
	for i, e := range entries {
		l := linked{Entry: e, next: noStream, child: noStream}
		at := first + len(out)
		inner := flatten(e.Entries, at+1)
		if len(inner) > 0 {
			l.child = uint32(at + 1) //nolint:gosec // a test file is small
		}
		if i < len(entries)-1 {
			l.next = uint32(at + 1 + len(inner)) //nolint:gosec // a test file is small
		}
		out = append(append(out, l), inner...)
	}
	return out
}

// Build returns the file [File] returns, and fails t when there is none.
func Build(t testing.TB, major uint16, entries []Entry) []byte {
	t.Helper()
	data, err := File(major, entries)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// File returns a compound file (MS-CFB) of the given version holding
// entries at the root, the streams under 4096 bytes in the mini stream. The
// directory is a right-leaning chain, which MS-CFB, 2.6.4 allows readers to
// accept. It fails for entries past the 109 sectors of allocation table the
// header lists: 7 MB in version 3, 446 MB in version 4.
func File(major uint16, entries []Entry) ([]byte, error) {
	streams := flatten(entries, 1)
	shift := uint16(9)
	if major == 4 {
		shift = 12
	}
	ss := 1 << shift
	per := ss / 4
	le := binary.LittleEndian
	type placed struct {
		start uint32
		mini  bool
	}
	var mini []byte
	var miniFAT []uint32
	pos := make([]placed, len(streams))
	for i, s := range streams {
		if len(s.Data) >= 4096 || len(s.Data) == 0 {
			continue
		}
		start := uint32(len(mini) / 64) //nolint:gosec // a test file is small
		n := (len(s.Data) + 63) / 64
		for j := range n {
			next := uint32(endOfChain)
			if j < n-1 {
				next = start + uint32(j) + 1
			}
			miniFAT = append(miniFAT, next)
		}
		mini = append(mini, s.Data...)
		mini = append(mini, make([]byte, n*64-len(s.Data))...)
		pos[i] = placed{start, true}
	}
	var sectors [][]byte
	var fat []uint32
	addChain := func(b []byte) uint32 {
		if len(b) == 0 {
			return endOfChain
		}
		start := uint32(len(sectors)) //nolint:gosec // a test file is small
		n := (len(b) + ss - 1) / ss
		for j := range n {
			sec := make([]byte, ss)
			copy(sec, b[j*ss:])
			sectors = append(sectors, sec)
			next := uint32(endOfChain)
			if j < n-1 {
				next = start + uint32(j) + 1
			}
			fat = append(fat, next)
		}
		return start
	}
	dir := make([]byte, dirEntryBytes*(1+len(streams)))
	entry := func(i int, name string, typ byte, right, child, start uint32, size uint64) {
		e := dir[i*dirEntryBytes:]
		u := utf16.Encode([]rune(name))
		for j, c := range u {
			le.PutUint16(e[2*j:], c)
		}
		le.PutUint16(e[0x40:], uint16(2*len(u)+2)) //nolint:gosec // a test file is small
		e[0x42], e[0x43] = typ, 1
		le.PutUint32(e[0x44:], noStream)
		le.PutUint32(e[0x48:], right)
		le.PutUint32(e[0x4C:], child)
		le.PutUint32(e[0x74:], start)
		le.PutUint64(e[0x78:], size)
	}
	firstDir := addChain(dir)
	miniFATBytes := make([]byte, 4*len(miniFAT))
	for i, v := range miniFAT {
		le.PutUint32(miniFATBytes[4*i:], v)
	}
	firstMiniFAT := addChain(miniFATBytes)
	miniStart := addChain(mini)
	for i, s := range streams {
		if !pos[i].mini {
			pos[i].start = addChain(s.Data)
		}
	}
	child := uint32(noStream)
	if len(streams) > 0 {
		child = 1
	}
	rootStart := miniStart
	if len(mini) == 0 {
		rootStart = endOfChain
	}
	entry(0, "Root Entry", typeRoot, noStream, child, rootStart, uint64(len(mini)))
	for i, s := range streams {
		if s.Entries != nil {
			entry(i+1, s.Name, typeStorage, s.next, s.child, 0, 0)
			continue
		}
		start := pos[i].start
		if len(s.Data) == 0 {
			start = endOfChain
		}
		entry(i+1, s.Name, typeStream, s.next, noStream, start, uint64(len(s.Data)))
	}
	// The directory was placed before its entries were written: copy them
	// into its sectors.
	for j := 0; j*ss < len(dir); j++ {
		copy(sectors[int(firstDir)+j], dir[j*ss:]) // fits int: a test file is small
	}
	nFAT := 1
	for (len(sectors)+nFAT+per-1)/per > nFAT {
		nFAT++
	}
	if nFAT > headerDIFAT {
		return nil, fmt.Errorf("%d FAT sectors need a DIFAT", nFAT)
	}
	fatStart := uint32(len(sectors)) //nolint:gosec // a test file is small
	for range nFAT {
		fat = append(fat, 0xFFFFFFFD)
	}
	for len(fat)%per != 0 {
		fat = append(fat, freeSect)
	}
	for j := range nFAT {
		sec := make([]byte, ss)
		for k := range per {
			le.PutUint32(sec[4*k:], fat[j*per+k])
		}
		sectors = append(sectors, sec)
	}
	hdr := make([]byte, ss)
	copy(hdr, "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")
	le.PutUint16(hdr[0x18:], 0x3E)
	le.PutUint16(hdr[0x1A:], major)
	le.PutUint16(hdr[0x1C:], 0xFFFE)
	le.PutUint16(hdr[0x1E:], shift)
	le.PutUint16(hdr[0x20:], 6)
	le.PutUint32(hdr[0x2C:], uint32(nFAT))
	le.PutUint32(hdr[0x30:], firstDir)
	le.PutUint32(hdr[0x38:], 4096)
	le.PutUint32(hdr[0x3C:], firstMiniFAT)
	le.PutUint32(hdr[0x40:], uint32((len(miniFATBytes)+ss-1)/ss)) //nolint:gosec // a test file is small
	le.PutUint32(hdr[0x44:], endOfChain)
	for i := range headerDIFAT {
		v := uint32(freeSect)
		if i < nFAT {
			v = fatStart + uint32(i)
		}
		le.PutUint32(hdr[0x4C+4*i:], v)
	}
	out := bytes.NewBuffer(hdr)
	for _, s := range sectors {
		out.Write(s)
	}
	return out.Bytes(), nil
}
