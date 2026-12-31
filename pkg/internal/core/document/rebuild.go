package document

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/core/xref"
)

// nextObjHeader returns the first indirect object header, such as "12 0 obj",
// in chunk at or after from: 0, or the end of the header before. m[0]:m[1] is
// the header, m[2]:m[3] the object number and m[4]:m[5] the generation number.
//
// It matches what the regular expression (\d+)\s+(\d+)\s+obj\b matches. That
// expression tries every byte of a file, so this searches for "obj" and reads
// the header backwards. A walk back stops at the "j" of an earlier "obj" at the
// latest: headers cannot overlap, and no byte is walked twice.
func nextObjHeader(chunk []byte, from int) (m [6]int, ok bool) {
	for {
		i := bytes.Index(chunk[from:], []byte("obj"))
		if i < 0 {
			return m, false
		}
		at := from + i
		from = at + len("obj")
		// \b: no ASCII letter, digit or underscore follows.
		if from < len(chunk) {
			if c := chunk[from]; c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
				continue
			}
		}
		genEnd := spaceRunStart(chunk, at)
		genStart := digitRunStart(chunk, genEnd)
		numEnd := spaceRunStart(chunk, genStart)
		numStart := digitRunStart(chunk, numEnd)
		if numStart < numEnd && numEnd < genStart && genStart < genEnd && genEnd < at {
			return [6]int{numStart, from, numStart, numEnd, genStart, genEnd}, true
		}
	}
}

// spaceRunStart returns where the run of white space that ends at end starts.
// The set is that of the expression's \s: unlike [lexer.IsWhitespace], it
// leaves out NUL.
func spaceRunStart(b []byte, end int) int {
	for end > 0 {
		switch b[end-1] {
		case ' ', '\t', '\n', '\f', '\r':
			end--
		default:
			return end
		}
	}
	return end
}

// digitRunStart returns where the run of ASCII digits that ends at end starts.
func digitRunStart(b []byte, end int) int {
	for end > 0 && '0' <= b[end-1] && b[end-1] <= '9' {
		end--
	}
	return end
}

// rebuildXRef performs a brute-force scan of the entire file to reconstruct
// a cross-reference table when the original xref data is damaged or missing.
// It finds every "N G obj" header, records its byte offset, and locates the
// trailer dictionary. It records the entries and the trailer on d, and
// synthesizes a minimal trailer when the file yields none.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100982.pdf, thread_100_100983.pdf: both end with
//     `trailer<</Size N/ID[...]>>` and carry `/Info N 0 R /Root N 0 R /Prev N`
//     in a trailer near the start, whose own startxref offset is a malformed
//     0. Without the /Info recovery, ISO 19005-4, 6.1.3 t4 and t5 reported
//     nothing on them while veraPDF reported both.
func (d *Document) rebuildXRef(ctx context.Context) error {
	found, err := d.scanForRebuild(ctx)
	if err != nil {
		return fmt.Errorf("rebuilding the cross-reference table: %w", err)
	}
	entries := found.entries
	if len(entries) == 0 {
		return fmt.Errorf("%w: rebuild found no objects", ErrDamagedXRef)
	}

	trailer, err := d.recoverTrailer(ctx, found)
	if err != nil {
		// Last-resort: synthesize a minimal trailer. The file has
		// parseable objects but no recoverable trailer, so downstream
		// recovery has to locate /Root by scanning object bodies.
		// ResolveCatalog walks the entry table looking for a
		// dictionary tagged /Type /Catalog, which does not require a
		// pre-computed /Root.
		trailer = synthesizeTrailer(entries)
		d.TrailerSynthesized = true
	} else if _, hasInfo := trailer["Info"]; !hasInfo {
		// A damaged file's LAST trailer can be a stub while the real one,
		// carrying /Info, /Root and /Prev, sits earlier with a malformed
		// startxref offset of its own. ISO 19005-4, 6.1.3 t4 and t5 read the
		// trailer /Info, so it is recovered from the earlier one.
		//
		// Only /Info is recovered. /Root is deliberately left alone:
		// [ResolveCatalog] scans for /Type /Catalog when the trailer has none.
		// This branch also never runs for a synthesized trailer, so a trailer
		// litho invented gains nothing it cannot evidence.
		if infoRef, ok := d.findTrailerInfoRef(ctx, found); ok {
			trailer["Info"] = infoRef
		}
	}

	d.xrefEntries = entries
	d.Index.Trailer = trailer

	return nil
}

// rebuildScan is what one pass over a damaged file finds, each list in the
// order of the file.
type rebuildScan struct {
	// entries holds the last definition of each object number.
	entries map[int]xref.XRefEntry
	// headers holds the offset of every object header.
	headers []int64
	// trailers holds the offset just past every "trailer" keyword.
	trailers []int64
	// eofs holds the offset just past every "%%EOF" marker.
	eofs []int64
	// blanks holds where the white space before a header starts, by the offset
	// of the header, for those [Document.headerPointedAt] looked at.
	blanks map[int64]int64
}

// scanForRebuild reads the whole file once for a rebuild.
func (d *Document) scanForRebuild(ctx context.Context) (*rebuildScan, error) {
	found := &rebuildScan{entries: make(map[int]xref.XRefEntry), blanks: make(map[int64]int64)}
	err := scanFile(ctx, d.r, d.size, func(c scanChunk) int {
		found.trailers = appendKeywordEnds(found.trailers, c, trailerKeyword)
		found.eofs = appendKeywordEnds(found.eofs, c, eofKeyword)
		for m, ok := nextObjHeader(c.data, 0); ok; m, ok = nextObjHeader(c.data, m[1]) {
			// The chunk may start inside the object number of a header longer
			// than a chunk keeps: "7 0 obj" of "17 0 obj".
			if m[0] == 0 && c.base > 0 || !c.inner(m[1]) {
				continue
			}
			// ISO 32000-1, Annex C, Table C.1 holds an object and a
			// generation number to 32 bits: a header past it is skipped
			// on every platform.
			objNum, _, okNum := readDecimal(c.data, m[2])
			genNum, _, okGen := readDecimal(c.data, m[4])
			if !okNum || !okGen {
				continue
			}
			// Keep the last occurrence: in incrementally updated PDFs,
			// later definitions override earlier ones.
			at := c.base + int64(m[0])
			found.entries[objNum] = xref.XRefEntry{Offset: at, Generation: genNum, Type: xref.XRefTypeNormal}
			if n := len(found.headers); n == 0 || at > found.headers[n-1] {
				found.headers = append(found.headers, at)
			}
		}
		return openHeaderStart(c.data)
	})
	return found, err
}

// The keywords a rebuild looks for besides object headers.
var (
	trailerKeyword = []byte("trailer")
	eofKeyword     = []byte("%%EOF")
)

// appendKeywordEnds appends to ends the offset just past each keyword in c,
// less those the chunk before c held too.
func appendKeywordEnds(ends []int64, c scanChunk, keyword []byte) []int64 {
	for from := 0; ; {
		i := bytes.Index(c.data[from:], keyword)
		if i < 0 {
			return ends
		}
		from += i + len(keyword)
		if end := c.base + int64(from); len(ends) == 0 || end > ends[len(ends)-1] {
			ends = append(ends, end)
		}
	}
}

// endAfter returns where what starts at offset ends at the latest: at the next
// object header or "trailer" keyword of the file, or at size, its end. A
// damaged file has no table to bound an object by, and a dictionary left open
// would otherwise be read to the end of the file, once for every pointer to it.
func (s *rebuildScan) endAfter(offset, size int64) int64 {
	end := size
	if i, _ := slices.BinarySearch(s.headers, offset+1); i < len(s.headers) {
		end = s.headers[i]
	}
	if i, _ := slices.BinarySearch(s.trailers, offset+1); i < len(s.trailers) {
		end = min(end, s.trailers[i]-int64(len(trailerKeyword)))
	}
	return end
}

// parseFound parses the object at offset, up to the end found gives it. It
// returns nil for one that does not parse, which it logs.
func (d *Document) parseFound(ctx context.Context, found *rebuildScan, offset int64) ast.PdfObject {
	lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, offset))
	obj, err := parser.NewParser(lex).WithObjectLimit(d.objectLimit()).WithObjectEnd(found.endAfter(offset, d.size)).ParseObject(ctx)
	if err != nil {
		d.Logger.Debug("parsing a trailer candidate", slog.Int64("offset", offset), slog.Any("err", err))
		return nil
	}
	return obj
}

// expandObjectStreamsForRebuild augments a raw-scan rebuild with the objects
// held inside recovered object streams, registering each as a compressed entry.
// It never overrides an entry already recovered (an uncompressed copy, or a
// later incremental update, supersedes the stream copy) and tolerates
// unparseable or encrypted streams: recovery is best-effort.
//
// # Corpus evidence
//
//   - pdfjs issue14269.pdf: ordering object streams by object number let an
//     old revision's stream win, and the file came back with the first
//     revision's /Annots array, one signature widget short.
func (d *Document) expandObjectStreamsForRebuild(ctx context.Context, entries map[int]xref.XRefEntry) {
	// A definition later in the file supersedes an earlier one, which is the
	// rule the raw scan above already follows for uncompressed headers. Object
	// streams have to follow it too: ordering them by object number instead
	// lets an OLD revision's stream win.
	srcOffset := make(map[int]int64, len(entries))
	stmCandidates := make([]int, 0, len(entries))
	for objNum, e := range entries {
		if e.Type == xref.XRefTypeNormal {
			stmCandidates = append(stmCandidates, objNum)
			srcOffset[objNum] = e.Offset
		}
	}
	slices.SortFunc(stmCandidates, func(a, b int) int {
		return cmp.Compare(entries[a].Offset, entries[b].Offset)
	})

	for _, objStmNum := range stmCandidates {
		if ctx.Err() != nil {
			return
		}
		obj, err := d.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: objStmNum})
		if err != nil {
			d.Logger.Debug("resolving an object stream candidate", slog.Int("object_number", objStmNum), slog.Any("err", err))
			continue
		}
		stream, ok := obj.(ast.PdfStream)
		if !ok {
			continue
		}
		if name, _ := stream.Dict["Type"].(ast.PdfName); name != "ObjStm" {
			continue
		}
		data, err := d.parseObjectStream(ctx, objStmNum, map[int]bool{})
		if err != nil || data == nil {
			d.Logger.Debug("reading a recovered object stream", slog.Int("object_number", objStmNum), slog.Any("err", err))
			continue
		}
		stmOffset := entries[objStmNum].Offset
		for idx, contained := range data.objNums {
			if contained <= 0 || contained == objStmNum {
				continue
			}
			// Keep whichever definition sits later in the file.
			if prev, exists := srcOffset[contained]; exists && prev >= stmOffset {
				continue
			}
			entries[contained] = xref.XRefEntry{
				Type:        xref.XRefTypeCompressed,
				ObjStmNum:   objStmNum,
				ObjStmIndex: idx,
			}
			srcOffset[contained] = stmOffset
		}
	}
}

// synthesizeTrailer builds a minimal trailer for documents whose
// original trailer is unrecoverable. Only /Size is set to the highest
// object number plus one. /Root is intentionally omitted so the
// catalog-recovery path sees a missing pointer and performs its scan.
func synthesizeTrailer(entries map[int]xref.XRefEntry) ast.PdfDict {
	maxObj := 0
	for objNum := range entries {
		if objNum > maxObj {
			maxObj = objNum
		}
	}
	return ast.PdfDict{
		"Size": ast.PdfInt(maxObj) + 1,
	}
}

// recoveryTailBytes is how much of the end of the file
// [Document.recoverTrailer] trusts over the last "trailer" keyword: a %%EOF
// marker in it is likely that of the newest revision, or of one shortly before.
// It orders the candidates and bounds none.
const recoveryTailBytes = 65536

// startXRefLookbackBytes is how far before a %%EOF marker
// [Document.trailerViaStartXRef] looks for its startxref keyword, enough for
// the keyword, a byte offset and their line ends. It is a bound of recovery: a
// file whose keyword lies further back gives its trailer another way.
const startXRefLookbackBytes = 60

// recoverTrailer locates the trailer dictionary of a damaged file. It follows
// the startxref pointers in the tail of the file, newest first, since one may
// point to a cross-reference stream, whose dictionary is the trailer. It then
// takes the last "trailer" keyword of the file, and follows the pointers before
// the tail only when that gives none.
func (d *Document) recoverTrailer(ctx context.Context, found *rebuildScan) (ast.PdfDict, error) {
	tail, _ := slices.BinarySearch(found.eofs, d.size-recoveryTailBytes)
	tried := make(map[int64]struct{})
	if dict := d.trailerViaStartXRef(ctx, found, found.eofs[tail:], tried); dict != nil {
		return dict, nil
	}
	if n := len(found.trailers); n > 0 {
		if dict, ok := d.parseFound(ctx, found, found.trailers[n-1]).(ast.PdfDict); ok {
			return dict, nil
		}
	}
	if dict := d.trailerViaStartXRef(ctx, found, found.eofs[:tail], tried); dict != nil {
		return dict, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("looking for a trailer: %w", err)
	}
	return nil, errors.New("no trailer dictionary found in the file")
}

// trailerViaStartXRef tries the startxref pointer before each %%EOF marker
// eofs lists the end of, last first, and returns the first trailer one leads to:
// the dictionary of a cross-reference stream, or the one that follows a table.
// It returns nil when none does.
//
// A pointer counts for the object header or the trailer keyword it leads to, and
// tried holds the offsets of those already parsed, which it neither parses
// again nor returns. What two of them start does not overlap, so any number of
// pointers parses each once.
func (d *Document) trailerViaStartXRef(ctx context.Context, found *rebuildScan, eofs []int64, tried map[int64]struct{}) ast.PdfDict {
	for _, end := range slices.Backward(eofs) {
		if ctx.Err() != nil {
			return nil
		}
		at, table, ok := d.pointedXRef(end - int64(len(eofKeyword)))
		if !ok {
			continue
		}
		if table {
			i, _ := slices.BinarySearch(found.trailers, at)
			if i == len(found.trailers) {
				continue
			}
			at = found.trailers[i]
		} else if at, ok = d.headerPointedAt(ctx, found, at); !ok {
			continue
		}
		if _, seen := tried[at]; seen {
			continue
		}
		tried[at] = struct{}{}
		switch obj := d.parseFound(ctx, found, at).(type) {
		case ast.PdfDict:
			if table {
				return obj
			}
		case ast.PdfStream:
			if name, _ := obj.Dict["Type"].(ast.PdfName); !table && name == "XRef" {
				return obj.Dict
			}
		}
	}
	return nil
}

// headerPointedAt returns the offset of the object header at offset, or behind
// the white space there, and false when anything else stands before the next
// header of the file. It measures the white space before a header once.
//
// # Corpus evidence
//
//   - pdfjs bug1770750.pdf: the startxref offset is that of the line end
//     before a cross-reference stream.
func (d *Document) headerPointedAt(ctx context.Context, found *rebuildScan, offset int64) (int64, bool) {
	i, _ := slices.BinarySearch(found.headers, offset)
	if i == len(found.headers) {
		return 0, false
	}
	header := found.headers[i]
	blank, known := found.blanks[header]
	if !known {
		blank = d.blankRunStart(ctx, header)
		found.blanks[header] = blank
	}
	return header, offset >= blank
}

// blankRunStart returns where the run of white space that ends at end starts, or
// where the bytes before it do not read or ctx is done.
func (d *Document) blankRunStart(ctx context.Context, end int64) int64 {
	var buf [512]byte
	for end > 0 && ctx.Err() == nil {
		b := buf[:min(end, int64(len(buf)))]
		if n, err := d.r.ReadAt(b, end-int64(len(b))); n < len(b) {
			d.Logger.Debug("reading before an object header", slog.Int64("offset", end), slog.Any("err", err))
			return end
		}
		for i := len(b); i > 0; i-- {
			if !lexer.IsWhitespace(b[i-1]) {
				return end - int64(len(b)-i)
			}
		}
		end -= int64(len(b))
	}
	return end
}

// pointedXRef returns the offset the startxref keyword before the %%EOF marker
// at eof gives, and whether a cross-reference table starts there. It returns
// false when no such keyword gives an offset in the file.
func (d *Document) pointedXRef(eof int64) (offset int64, table, ok bool) {
	var region [startXRefLookbackBytes]byte
	n, err := d.r.ReadAt(region[:min(eof, startXRefLookbackBytes)], max(0, eof-startXRefLookbackBytes))
	if err != nil && err != io.EOF {
		d.Logger.Debug("reading before an %%EOF marker", slog.Int64("offset", eof), slog.Any("err", err))
		return 0, false, false
	}
	keyword := []byte("startxref")
	i := bytes.LastIndex(region[:n], keyword)
	if i < 0 {
		return 0, false, false
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(string(region[i+len(keyword):n])), "%d", &offset); err != nil || offset <= 0 || offset >= d.size {
		return 0, false, false
	}
	var probe [16]byte
	if _, err := d.r.ReadAt(probe[:], offset); err != nil {
		if err != io.EOF {
			d.Logger.Debug("reading at a startxref offset", slog.Int64("offset", offset), slog.Any("err", err))
		}
		return 0, false, false
	}
	return offset, bytes.HasPrefix(bytes.TrimSpace(probe[:]), []byte("xref")), true
}

// findTrailerInfoRef returns the /Info value of the newest trailer in the file
// that states one, for a rebuild whose recovered trailer has none.
//
// The trailer carrying /Info can sit near the start of a large document, behind
// a stub trailer at the end, so every trailer of the file is a candidate.
// Candidates are examined newest first, matching the rule the rebuild's object
// scan already follows, and only /Info is read. It reports nothing found once
// ctx is done.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100982.pdf, thread_100_100983.pdf: the stub trailer
//     is last while the trailer carrying /Info sits about a kilobyte into a
//     hundred-kilobyte document.
func (d *Document) findTrailerInfoRef(ctx context.Context, found *rebuildScan) (ast.PdfObject, bool) {
	for _, at := range slices.Backward(found.trailers) {
		if ctx.Err() != nil {
			return nil, false
		}
		dict, _ := d.parseFound(ctx, found, at).(ast.PdfDict)
		if info, ok := dict["Info"]; ok {
			return info, true
		}
	}
	return nil, false
}
