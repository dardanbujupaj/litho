package document

import (
	"bytes"
	"cmp"
	"context"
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
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// rebuildChunkSize is the read buffer size of the whole-file scans a rebuild
// runs, for object headers and for trailer keywords.
const rebuildChunkSize = 64 * 1024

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
	entries := make(map[int]xref.XRefEntry)

	// Scan the file in overlapping chunks to avoid missing headers that
	// span a chunk boundary. The overlap must be large enough to cover the
	// longest plausible "N G obj" header (e.g. "999999999 65535 obj" = ~25 bytes).
	const overlap = 64

	buf := make([]byte, rebuildChunkSize+overlap)
	var filePos int64

	for filePos < d.size {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("rebuild xref at %d: %w", filePos, err)
		}

		readLen := min(int64(len(buf)), d.size-filePos)
		n, err := d.r.ReadAt(buf[:readLen], filePos)
		if err != nil && err != io.EOF {
			return fmt.Errorf("rebuild xref read error at %d: %w", filePos, err)
		}
		if n == 0 {
			break
		}

		chunk := buf[:n]
		for m, ok := nextObjHeader(chunk, 0); ok; m, ok = nextObjHeader(chunk, m[1]) {
			// The chunk may start inside the object number: "7 0 obj" of
			// "17 0 obj". The chunk before holds the header whole.
			if m[0] == 0 && filePos > 0 {
				continue
			}
			absOffset := filePos + int64(m[0])

			// ISO 32000-1, Annex C, Table C.1 holds an object and a
			// generation number to 32 bits: a header past it is skipped
			// on every platform.
			objNum, err := intconv.Atoi32(string(chunk[m[2]:m[3]]))
			if err != nil {
				continue
			}
			genNum, err := intconv.Atoi32(string(chunk[m[4]:m[5]]))
			if err != nil {
				continue
			}

			// Keep the last occurrence: in incrementally updated PDFs,
			// later definitions override earlier ones.
			entries[objNum] = xref.XRefEntry{
				Offset:     absOffset,
				Generation: genNum,
				Type:       1,
			}
		}

		// Advance past the chunk, minus the overlap to catch boundary spans.
		advance := int64(n) - overlap
		if advance <= 0 {
			break
		}
		filePos += advance
	}

	if len(entries) == 0 {
		return fmt.Errorf("%w: rebuild found no objects", ErrDamagedXRef)
	}

	trailer, err := d.findLastTrailer(ctx)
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
		if infoRef, ok := d.findTrailerInfoRef(ctx); ok {
			trailer["Info"] = infoRef
		}
	}

	d.xrefEntries = entries
	d.Index.Trailer = trailer

	return nil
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

// maxRecoveredTrailers caps how many trailer dictionaries
// [Document.findTrailerInfoRef] parses. Anti-DoS guard, not spec-mandated: the
// count of "trailer" keywords is untrusted input, while a real file carries one
// per revision and a handful of revisions is already unusual.
const maxRecoveredTrailers = 16

// maxRecoveryTailBytes is how many bytes at the end of the file
// [Document.findTrailerViaStartXRef] searches for %%EOF markers. The window is
// large because an incremental update can put much data between the last two
// markers. It is an anti-DoS guard, not spec-mandated: the newest revision ends
// the file, so its marker is inside the window. An earlier marker outside it is
// not tried.
const maxRecoveryTailBytes = 65536

// startXRefLookbackBytes is how far before a %%EOF marker
// [Document.findTrailerViaStartXRef] looks for its startxref keyword, enough
// for the keyword, a byte offset and their line ends.
const startXRefLookbackBytes = 60

// maxRecoveryXRefTableBytes bounds the window
// [Document.parseTrailerAfterXRef] reads to find the trailer that follows a
// table. It is an anti-DoS guard, not spec-mandated: a table runs as long as
// the file makes it. A table of up to about 3,000 entries fits the window with
// its trailer keyword. A trailer past it is not read from this startxref
// pointer.
const maxRecoveryXRefTableBytes = 65536

// findTrailerInfoRef returns the /Info value of the newest trailer in the file
// that states one, for a rebuild whose recovered trailer has none.
//
// The scan runs over the whole file rather than a window near the end: the
// trailer carrying /Info can sit near the start of a large document, behind a
// stub trailer at the end, so a tail window never reaches it. Candidates are
// examined newest first, matching the rule the rebuild's object scan already
// follows, and only /Info is read.
//
// The scan reads the whole file, so it checks ctx once per chunk and reports
// nothing found once the caller cancels.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100982.pdf, thread_100_100983.pdf: the stub trailer
//     is last while the trailer carrying /Info sits about a kilobyte into a
//     hundred-kilobyte document.
func (d *Document) findTrailerInfoRef(ctx context.Context) (ast.PdfObject, bool) {
	keyword := []byte("trailer")
	const overlap = 16 // longer than the keyword, so a chunk boundary cannot split it.

	var offsets []int64
	buf := make([]byte, rebuildChunkSize)
	for filePos := int64(0); filePos < d.size; {
		if ctx.Err() != nil {
			return nil, false
		}
		// A short read, whatever cut it, is searched in the bytes it gave.
		n, err := d.r.ReadAt(buf, filePos)
		if err != nil && err != io.EOF {
			d.Logger.Debug("scanning for trailer keywords", slog.Int64("offset", filePos), slog.Any("err", err))
		}
		if n == 0 {
			break
		}
		chunk := buf[:n]
		for searched := 0; ; {
			idx := bytes.Index(chunk[searched:], keyword)
			if idx == -1 {
				break
			}
			off := filePos + int64(searched+idx) + int64(len(keyword))
			// Chunks overlap so a keyword cannot be split across a boundary,
			// which means one inside the overlap region is seen twice. Offsets
			// only ever increase, so dropping a repeat keeps
			// maxRecoveredTrailers a bound on DISTINCT trailers rather than
			// on sightings.
			if len(offsets) == 0 || off > offsets[len(offsets)-1] {
				offsets = append(offsets, off)
			}
			searched += idx + len(keyword)
		}
		if err != nil {
			break
		}
		advance := int64(n) - overlap
		if advance <= 0 {
			break
		}
		filePos += advance
	}

	for i := len(offsets) - 1; i >= 0 && len(offsets)-i <= maxRecoveredTrailers; i-- {
		lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, offsets[i]))
		obj, err := parser.NewParser(lex).WithObjectLimit(d.objectLimit()).ParseObject(ctx)
		if err != nil {
			d.Logger.Debug("parsing a trailer candidate", slog.Int64("offset", offsets[i]), slog.Any("err", err))
			continue
		}
		dict, ok := obj.(ast.PdfDict)
		if !ok {
			continue
		}
		if infoRef, ok := dict["Info"]; ok {
			return infoRef, true
		}
	}
	return nil, false
}

// findLastTrailer locates the document's authoritative trailer dictionary.
// It first follows the startxref pointers, newest first (one may point to a
// cross-reference stream whose dict IS the trailer). Falls back to scanning
// for the last "trailer" keyword.
func (d *Document) findLastTrailer(ctx context.Context) (ast.PdfDict, error) {
	if dict := d.findTrailerViaStartXRef(ctx); dict != nil {
		return dict, nil
	}

	const searchBuf = 4096
	searchSize := min(d.size, int64(searchBuf))

	// Each pass doubles the window, so a file holding no trailer keyword is
	// read almost in full before the scan gives up. Check ctx once per pass.
	for window := searchSize; window <= d.size; window = min(window*2, d.size) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("scanning for the last trailer: %w", err)
		}
		buf := make([]byte, window)
		offset := d.size - window
		_, err := d.r.ReadAt(buf, offset)
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("failed to read trailer region: %w", err)
		}

		idx := bytes.LastIndex(buf, []byte("trailer"))
		if idx == -1 {
			if window >= d.size {
				break
			}
			continue
		}

		dictStart := offset + int64(idx) + int64(len("trailer"))
		lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, dictStart))
		p := parser.NewParser(lex).WithObjectLimit(d.objectLimit())
		obj, err := p.ParseObject(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to parse trailer dictionary: %w", err)
		}

		dict, ok := obj.(ast.PdfDict)
		if !ok {
			return nil, fmt.Errorf("trailer is not a dictionary: %T", obj)
		}
		return dict, nil
	}

	return nil, fmt.Errorf("trailer keyword not found in file")
}

// findTrailerViaStartXRef scans backwards through the %%EOF markers in the
// last [maxRecoveryTailBytes] bytes and tries each startxref pointer. Returns
// the trailer from the first valid one found (cross-reference stream dict or
// traditional xref trailer).
func (d *Document) findTrailerViaStartXRef(ctx context.Context) ast.PdfDict {
	searchSize := min(d.size, maxRecoveryTailBytes)
	buf := make([]byte, searchSize)
	baseOffset := d.size - searchSize
	if _, err := d.r.ReadAt(buf, baseOffset); err != nil && err != io.EOF {
		d.Logger.Debug("reading the file tail for %%EOF markers", slog.Int64("offset", baseOffset), slog.Any("err", err))
		return nil
	}

	eofPattern := []byte("%%EOF")
	var eofPositions []int
	pos := len(buf)
	for {
		idx := bytes.LastIndex(buf[:pos], eofPattern)
		if idx == -1 {
			break
		}
		eofPositions = append(eofPositions, idx)
		pos = idx
	}

	// Try each %%EOF's startxref, newest first.
	for _, eofIdx := range eofPositions {
		if ctx.Err() != nil {
			return nil
		}
		region := buf[max(0, eofIdx-startXRefLookbackBytes):eofIdx]
		sxrIdx := bytes.LastIndex(region, []byte("startxref"))
		if sxrIdx == -1 {
			continue
		}
		after := strings.TrimSpace(string(region[sxrIdx+len("startxref"):]))
		var xrefOffset int64
		if _, err := fmt.Sscanf(after, "%d", &xrefOffset); err != nil {
			continue
		}
		if xrefOffset <= 0 || xrefOffset >= d.size {
			continue
		}

		probe := make([]byte, 16)
		if _, err := d.r.ReadAt(probe, xrefOffset); err != nil {
			if err != io.EOF {
				d.Logger.Debug("reading at a startxref offset", slog.Int64("offset", xrefOffset), slog.Any("err", err))
			}
			continue
		}
		trimmed := bytes.TrimSpace(probe)

		// Traditional xref table: parse the trailer after the table.
		if bytes.HasPrefix(trimmed, []byte("xref")) {
			if dict := d.parseTrailerAfterXRef(ctx, xrefOffset); dict != nil {
				return dict
			}
			continue
		}

		// Cross-reference stream: parse the object.
		if dict := d.parseXRefStreamDict(ctx, xrefOffset); dict != nil {
			return dict
		}
	}

	return nil
}

// parseTrailerAfterXRef reads an xref table at offset and returns its
// trailer dictionary. The xref entries themselves are discarded.
func (d *Document) parseTrailerAfterXRef(ctx context.Context, offset int64) ast.PdfDict {
	readLen := min(d.size-offset, maxRecoveryXRefTableBytes)
	buf := make([]byte, readLen)
	if _, err := d.r.ReadAt(buf, offset); err != nil && err != io.EOF {
		d.Logger.Debug("reading an xref table for its trailer", slog.Int64("offset", offset), slog.Any("err", err))
		return nil
	}
	idx := bytes.Index(buf, []byte("trailer"))
	if idx == -1 {
		return nil
	}
	dictStart := offset + int64(idx) + int64(len("trailer"))
	lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, dictStart))
	p := parser.NewParser(lex).WithObjectLimit(d.objectLimit())
	obj, err := p.ParseObject(ctx)
	if err != nil {
		d.Logger.Debug("parsing the trailer after an xref table", slog.Int64("offset", dictStart), slog.Any("err", err))
		return nil
	}
	dict, ok := obj.(ast.PdfDict)
	if !ok {
		return nil
	}
	return dict
}

// parseXRefStreamDict parses a cross-reference stream and returns its dict.
func (d *Document) parseXRefStreamDict(ctx context.Context, offset int64) ast.PdfDict {
	lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, offset))
	p := parser.NewParser(lex).WithObjectLimit(d.objectLimit())
	obj, err := p.ParseObject(ctx)
	if err != nil {
		d.Logger.Debug("parsing a cross-reference stream", slog.Int64("offset", offset), slog.Any("err", err))
		return nil
	}
	stream, ok := obj.(ast.PdfStream)
	if !ok {
		return nil
	}
	if stream.Dict == nil {
		return nil
	}
	if typeObj, ok := stream.Dict["Type"]; ok {
		if typeName, ok := typeObj.(ast.PdfName); ok && typeName == "XRef" {
			return stream.Dict
		}
	}
	return nil
}
