package document

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/core/xref"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// unboundedEndobjScanBytes bounds the search for the "endobj" of an object
// whose end nothing gives: its cross-reference offset does not lead to its
// header, or the offsets after it do not lead to theirs
// ([maxObjectEndProbes]). It is an anti-DoS guard, not spec-mandated: such
// objects can each run to the end of the file, and a table can list as many as
// it has bytes for. What is unchecked past it is one format rule of an object
// the table misplaces.
const unboundedEndobjScanBytes = 16384

// startXRefTailBytes is how many bytes at the end of the file [FindStartXRef]
// searches for the startxref keyword. It is a bound of recovery: a file that
// has the keyword further back is rebuilt from its objects.
const startXRefTailBytes = 1024

// FindStartXRef scans the last [startXRefTailBytes] bytes of the PDF for the
// startxref pointer and returns the byte offset it references.
func FindStartXRef(r io.ReaderAt, size int64) (int64, error) {
	bufSize := min(size, int64(startXRefTailBytes))

	buf := make([]byte, bufSize)
	_, err := r.ReadAt(buf, size-bufSize)
	if err != nil {
		return 0, fmt.Errorf("reading tail bytes for startxref: %w", err)
	}

	idx := bytes.LastIndex(buf, []byte("startxref"))
	if idx == -1 {
		return 0, fmt.Errorf("startxref not found")
	}

	sub := buf[idx+len("startxref"):]
	br := bytes.NewReader(sub)
	lex := lexer.NewLexer(ioat.NewReader(br, int64(len(sub)), 0))
	tok, err := lex.NextToken()
	if err != nil {
		return 0, fmt.Errorf("scanning token after startxref: %w", err)
	}
	if tok.Type != lexer.TokenNumber {
		return 0, fmt.Errorf("expected offset after startxref, got %v", tok.Value)
	}

	offset, err := strconv.ParseInt(tok.Value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing startxref offset: %w", err)
	}

	return offset, nil
}

// parseXRefChain locates the startxref pointer and walks the chain of xref
// tables/streams (via /Prev links) to populate d.Index.
func (d *Document) parseXRefChain(ctx context.Context) error {
	currentOffset, err := FindStartXRef(d.r, d.size)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDamagedXRef, err)
	}

	// A /Prev chain must terminate (ISO 32000-1 §7.5.8). A cyclic or
	// self-referential /Prev, from a crafted or corrupt file, would otherwise
	// re-parse the same xref section forever and hang the reader. Track visited
	// offsets and stop when one repeats, mirroring ResolveObject's cycle guard;
	// the entries parsed so far are kept (lenient recovery). The set bounds the
	// walk to the file's distinct offsets, so it is not a fixed anti-DoS cap.
	visited := make(map[int64]struct{})

	// The section furthest into the file answers the /ID rule, whichever order
	// the /Prev chain visits the sections in: see xref.Index.HighestOffsetTrailer.
	highestOffset := int64(-1)

	for currentOffset != 0 {
		if _, seen := visited[currentOffset]; seen {
			d.Logger.Debug("xref chain: /Prev cycle detected, stopping walk",
				"offset", currentOffset)
			break
		}
		visited[currentOffset] = struct{}{}

		lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, currentOffset)).WithStringLimit(d.objectLimit())
		tok, err := lex.NextToken()
		if err != nil {
			return fmt.Errorf("reading token at xref offset %d: %w", currentOffset, err)
		}

		var prev int64
		switch {
		case tok.Type == lexer.TokenKeyword && tok.Value == "xref":
			d.XRefTableOffsets = append(d.XRefTableOffsets, currentOffset)
			lex = lexer.NewLexer(ioat.NewReader(d.r, d.size, currentOffset)).WithStringLimit(d.objectLimit())
			// The section's entries are read into a map of their own and
			// merged under the entries of newer sections once read: a
			// number a newer section defines keeps that definition (ISO
			// 32000-1, 7.5.6), as the table parser would leave it reading
			// into the merged index. Only a hybrid section's /XRefStm needs
			// to tell its own table's entries from newer ones, and the
			// index itself still holds only the newer ones until the merge,
			// so no section copies the index.
			section := make(map[int]xref.XRefEntry)
			trailerDict, p, trailerViolations, err := xref.ParseXRefTable(ctx, lex, section, d.objectLimit())
			if err != nil {
				// The table's own error says why the parse stopped; a merge
				// the context cut short adds nothing to it.
				if mergeErr := d.mergeSection(ctx, section); mergeErr != nil {
					d.Logger.Debug("xref section merged in part", slog.Any("err", mergeErr))
				}
				return fmt.Errorf("parsing xref table at offset %d: %w", currentOffset, err)
			}
			prev = p
			d.Index.LastTrailer = trailerDict
			if currentOffset > highestOffset {
				highestOffset = currentOffset
				d.Index.HighestOffsetTrailer = trailerDict
			}
			if d.Index.Trailer == nil {
				d.Index.Trailer = trailerDict
				d.trailerFormatViolations = trailerViolations
			} else {
				d.trailerMergedKeys = append(d.trailerMergedKeys, mergeTrailerKeys(d.Index.Trailer, trailerDict)...)
			}

			// Hybrid-Reference (PDF 1.5, ISO 32000-1, 7.5.8.4): the trailer
			// may contain /XRefStm pointing to a compressed XRef stream whose
			// entries supplement the legacy plain-text table in the same
			// section. The stream overrides entries this section's plain
			// table gives but leaves entries from newer sections untouched,
			// so incremental updates keep their latest offsets.
			if xRefStmObj, ok := trailerDict["XRefStm"]; ok {
				if xRefStmOffset, ok := xRefStmObj.(ast.PdfInt); ok {
					if err := d.parseHybridXRefStream(ctx, int64(xRefStmOffset), section); err != nil {
						// As above: the stream's error says why.
						if mergeErr := d.mergeSection(ctx, section); mergeErr != nil {
							d.Logger.Debug("xref section merged in part", slog.Any("err", mergeErr))
						}
						return err
					}
				}
			}
			if err := d.takeSection(ctx, section); err != nil {
				return err
			}
		case tok.Type == lexer.TokenNumber:
			lex = lexer.NewLexer(ioat.NewReader(d.r, d.size, currentOffset))
			// The newest section's dictionary holds the file's trailer
			// (ISO 32000-1, 7.5.8.2), so it is read under format checking
			// for the reason [xref.ParseXRefTable] reads a trailer so.
			newest := d.Index.Trailer == nil
			p := parser.NewParser(lex).WithObjectLimit(d.objectLimit())
			if newest {
				p = p.WithFormatChecking()
			}
			obj, err := p.ParseObject(ctx)
			if err != nil {
				return fmt.Errorf("parsing xref stream object at offset %d: %w", currentOffset, err)
			}
			stream, ok := obj.(ast.PdfStream)
			if !ok {
				return fmt.Errorf("expected xref stream at offset %d, got %T", currentOffset, obj)
			}
			pVal, err := xref.ParseXRefStream(ctx, stream, d.xrefEntries, d.builtinFilters())
			if err != nil {
				return fmt.Errorf("parsing xref stream at offset %d: %w", currentOffset, err)
			}
			prev = pVal
			d.Index.LastTrailer = stream.Dict
			if currentOffset > highestOffset {
				highestOffset = currentOffset
				d.Index.HighestOffsetTrailer = stream.Dict
			}
			if newest {
				d.Index.Trailer = stream.Dict
				d.trailerStream = true
				d.trailerFormatViolations = xrefStreamTrailerViolations(p.FormatViolations)
			} else {
				d.trailerMergedKeys = append(d.trailerMergedKeys, mergeTrailerKeys(d.Index.Trailer, stream.Dict)...)
			}
		default:
			return fmt.Errorf("unexpected token at xref offset %d: %v", currentOffset, tok.Value)
		}

		// A revision's %%EOF follows its cross-reference section whichever
		// form that section takes, so record both. Recording after the switch
		// keeps a section that failed to parse out of the list.
		d.XRefSectionOffsets = append(d.XRefSectionOffsets, currentOffset)

		currentOffset = prev
	}

	return nil
}

// pruneUnrepresentableEntries drops cross-reference entries whose object number
// [objectNumberFits] refuses, and those numbered past [maxTrailerObjectCount]
// that the bytes do not bear out: an uncompressed object whose offset does not
// lead to its header, and a compressed one in an object stream the file does
// not have. An object the bytes hold is kept whatever its number.
//
// Object numbers reach the index from three untrusted places, none of which
// bounds them: a classic subsection header, an xref stream's /Index, and the
// raw-byte rebuild scan. Bogus entries are inert on read, so such a file opens
// everywhere, but every write derives its next object number from the highest
// one in the index, so one bogus entry sends every appended object past a
// number other readers accept.
//
// Compliance reads benefit too: such an entry would inflate the object count
// checked against the ISO 32000-1, Annex C limits.
//
// # Corpus evidence
//
//   - pdfjs GHOSTSCRIPT-698804-1-fuzzed.pdf: carries the header
//     "00000004294967296 3" in a 627-byte file. litho appended
//     "4294967299 0 obj" with a matching /Size, an object number past 2^32 that
//     qpdf refuses outright, turning a file both poppler and pikepdf accept
//     into one pikepdf rejects.
func (d *Document) pruneUnrepresentableEntries() {
	holds := func(objNum int, entry xref.XRefEntry) bool {
		return entry.Type == xref.XRefTypeNormal && objectHeaderMatches(d.r, entry.Offset, objNum)
	}
	for objNum, entry := range d.xrefEntries {
		if objNum >= 0 && objNum <= maxTrailerObjectCount {
			continue
		}
		if objectNumberFits(objNum) && (holds(objNum, entry) ||
			entry.Type == xref.XRefTypeCompressed && holds(entry.ObjStmNum, d.xrefEntries[entry.ObjStmNum])) {
			continue
		}
		delete(d.xrefEntries, objNum)
		d.Logger.Debug("dropping xref entry whose object number is out of range",
			slog.Int("object_number", objNum),
		)
	}
}

// objectNumberFits reports whether an object number leaves room above it for
// the numbers an edit adds, which a cross-reference table must still hold in
// 32 bits, as [xref.ParseXRefTable] and other readers do. This is a bound of
// the format: an object past it cannot be edited around.
//
// The bound is on the number itself, not on the file's length. An object number
// is a sparse identifier, not an index (ISO 32000-1, 7.3.10): a file may number
// five objects 8797 to 8801 and still be 8 kB, because the count of objects and
// the numbers they carry are independent. A bound by byte length would drop such
// objects from [Document.HighestObjectNumber], and an incremental update would
// then allocate numbers already in use and write a /Size that cuts the table
// short.
//
// A negative number is never valid. The entry count remains bounded by the file
// itself, since every entry costs bytes to list.
//
// # Corpus evidence
//
//   - pdfjs issue4573.pdf: 8474 bytes numbering objects up to 8801, for which
//     the byte-length bound answered 380. Rewriting the catalog at 8797 then
//     pushed the allocator to 8798 and the incremental trailer went out as
//     /Size 8798, which puts the page tree at 8798 and everything above it
//     past the end of the table. poppler read the file before litho touched it
//     and afterwards reported "Catalog dictionary does not contain a valid
//     Pages entry".
func objectNumberFits(objNum int) bool {
	return objNum >= 0 && objNum <= math.MaxInt32-maxTrailerObjectCount
}

// HighestObjectNumber returns the highest object number the file uses. A writer
// appending an incremental update allocates above it, so no new object can
// shadow one already in the bytes. Every allocator that adds objects to a
// document's own numbering is seeded from it.
//
// The cross-reference index alone does not answer this, and the gap is ordinary
// rather than exotic: an xref stream need not list itself, so the object holding
// it is often absent from the very index it defines, and an allocation from the
// index alone lands straight over the file's /Type /XRef stream. A mislabelled
// subsection header opens the same gap wider, leaving defined objects looking
// free.
//
// The trailer /Size is one greater than the highest object number used (ISO
// 32000-1, Table 15), which covers exactly the objects the index missed. Taking
// the larger of the two is never worse than the index alone: a /Size that
// understates the file, which broken producers do emit, simply loses to the
// index.
//
// /Size is bounded by [maxTrailerObjectCount] and not by the file's length. A
// file can reference an object number past its byte count, and every caller of
// this method is choosing the next object number to WRITE. Rejecting such a
// /Size would drop the estimate back to the index, and the update's own objects
// would land on top of ones the file references.
//
// A table and its /Size can both stop short of an object the bytes define, so
// the raw-byte augmentation runs first ([Document.AugmentXRef]) and adds every
// "N G obj" the scan finds. litho resolves a reference to such an object
// through the augmentation, as a reader rebuilding a damaged table does, so an
// object written at its number replaces it: a font's /Widths then reads the
// new object. The augmentation otherwise runs at the first lookup that misses
// the index, for whichever caller makes it, so an answer read from the index
// alone would depend on what the caller did before, and the same bytes would
// come out with different object numbers (CONTRIBUTING "Deterministic output").
// Running it here makes the answer a function of the bytes. It runs to
// completion at most once per Document. A run ctx cancels leaves the index as it
// stood, so the answer may then sit below an object the bytes define: a caller
// checks ctx.Err() before it numbers an object from the answer, and a later
// call under a live ctx runs the augmentation again. A nil ctx.Err() after the
// call means the augmentation completed, since only a done ctx stops it short.
//
// # Corpus evidence
//
//   - verapdf 6-1-4-t03-fail-a: defines objects 1-22 and indexes 1-21, and
//     litho appended its own object 22 straight over the file's /Type /XRef
//     stream.
//   - pdfjs bug1019475_1.pdf: lost object 586 the same way, to an appended
//     object written over its unlisted xref stream.
//   - pdfjs GHOSTSCRIPT-698804-1-fuzzed.pdf: a mislabelled subsection header
//     indexes only 0 and 1 while the file defines 1 through 6, leaving objects
//     2-4 looking free.
//   - pdfjs issue16091.pdf: the catalog names its page tree 156325 while the
//     trailer declares /Size 156342 in a 107 KB file, so the plausibility check
//     rejected /Size, the estimate fell back to the index, and the update's own
//     cross-reference stream was allocated at 156325, on top of the page tree
//     the catalog points at. Every reader then refused the output: poppler with
//     "Top-level pages object is wrong type (stream)" and qpdf with "unable to
//     find /Root dictionary", on a file both of them read before the edit.
//   - All corpora: seven files define objects past the numbers their table and
//     /Size cover, and they are the only files whose stamp, attachment,
//     metadata, signing and full-rewrite outputs change with the augmentation
//     run here. What qpdf --check and pdfinfo report on those outputs does not
//     change.
//   - pdfcpu pkg_testdata__testRot.pdf, pkg_testdata__testWithText.pdf: the
//     first object an edit added took the number of the file's unlisted
//     cross-reference stream, 9 and 23.
//   - pdfjs issue12714.pdf, issue18444.pdf: the same, at 117 and 390.
func (d *Document) HighestObjectNumber(ctx context.Context) int {
	if err := d.AugmentXRef(ctx); err != nil {
		// ctx is done, and the caller learns it from ctx.Err(); the answer
		// below is the index's as it stands.
		d.Logger.Debug("highest object number read without the raw-byte augmentation", slog.Any("err", err))
	}
	highest := 0
	// Under the read lock, because resolution registers objects it recovers by
	// scanning long after the index was built, on whichever goroutine missed.
	// For the same reason the number is bounded here as well as in the prune.
	d.mu.RLock()
	for objNum := range d.xrefEntries {
		if objNum > highest && objectNumberFits(objNum) {
			highest = objNum
		}
	}
	d.mu.RUnlock()
	if size, ok := d.trailerObjectCount(); ok && size-1 > highest {
		highest = size - 1
	}
	// The kids a promotion numbered past the file's objects are the
	// document's too (see [Document.PromoteDirectKids]).
	return max(highest, d.highestPromoted())
}

// ObjectGeneration returns the generation number the file gives an in-use
// object, or 0 when it defines no such object.
//
// A replacement written by an incremental update must carry it: an indirect
// reference names an object by number AND generation (ISO 32000-1, 7.3.10), so
// rewriting "3 1 obj" as "3 0 obj" leaves every "3 1 R" in the file pointing at
// an object that no longer answers. litho's own read does not show the fault:
// its index is keyed by object number alone, which is deliberate leniency on
// read.
//
// A free entry reports 0. Its generation is the one to use if the number is
// ever reused (ISO 32000-1, 7.5.4), not the identity of a live object, and
// nothing references a free object.
//
// # Corpus evidence
//
//   - pdfjs bug1393476.pdf: came out of "litho rotate" reporting the new angle
//     to litho and none at all to poppler or pikepdf.
func (d *Document) ObjectGeneration(objNum int) int {
	entry, ok := d.XRefEntry(objNum)
	if !ok || entry.Free {
		return 0
	}
	return entry.Generation
}

// DefinesObject reports whether the cross-reference table lists objNum as a
// live object, whatever resolving it later yields.
//
// It separates an object the file never defines, which ISO 32000-1, 7.3.9 makes
// equivalent to null, from one the file does define but litho failed to load.
// The rewrite needs that distinction: the first has nothing to lose, the second
// loses whatever the object held. Free entries report false, since nothing
// references a free object.
func (d *Document) DefinesObject(objNum int) bool {
	entry, ok := d.XRefEntry(objNum)
	return ok && !entry.Free
}

// maxTrailerObjectCount bounds how far a trailer /Size may push the next object
// number litho allocates, and is the object number past which the index is not
// believed without the bytes ([Document.pruneUnrepresentableEntries]). It is a
// bound of the format, not of what litho reads: ISO 32000-1, Table C.1 gives
// 8,388,607 as the most indirect objects of a file. /Size is file-derived and so
// untrusted, and a corrupt one must not send object numbers somewhere absurd.
// No object is lost to it: one numbered higher counts by its own bytes.
//
// # Corpus evidence
//
//   - All corpora: the largest fixture holds ~10^5 objects.
const maxTrailerObjectCount = 1 << 23

// trailerObjectCount returns the trailer /Size when it is a usable object count.
//
// Bounded by [maxTrailerObjectCount] rather than by the file size: the caller
// picks the next object number to write, and a file may reference an object
// number larger than its own byte count. See [Document.HighestObjectNumber].
func (d *Document) trailerObjectCount() (int, bool) {
	sizeObj, ok := d.Index.Trailer["Size"]
	if !ok {
		return 0, false
	}
	size, ok := sizeObj.(ast.PdfInt)
	if !ok || size <= 0 || size > maxTrailerObjectCount {
		return 0, false
	}
	return intconv.Clamp(size), true
}

// mergeTrailerKeys copies /Root and /Info from an older trailer into the
// primary trailer when they are missing. This handles linearized PDFs where
// these keys may only appear in the linearization hint trailer.
// /ID and /Encrypt are NOT merged because their presence/absence in the
// primary trailer is compliance-significant (PDF/A 6.1.3). It returns the keys
// it copied, which [Document.TrailerAsWritten] leaves out.
func mergeTrailerKeys(dst, src ast.PdfDict) []ast.PdfName {
	var copied []ast.PdfName
	for _, k := range []ast.PdfName{"Root", "Info"} {
		if _, exists := dst[k]; !exists {
			if v, ok := src[k]; ok {
				dst[k] = v
				copied = append(copied, k)
			}
		}
	}
	return copied
}

// parseHybridXRefStream parses a compressed XRef stream embedded in a
// hybrid-reference PDF into section, the entries of the classic section whose
// trailer names it. Entries from the stream override that section's own
// entries, so readers that understand compressed object streams always see
// the complete picture. Object numbers the index already holds, which newer
// sections registered, are left out, so incremental updates keep their latest
// offsets.
func (d *Document) parseHybridXRefStream(ctx context.Context, offset int64, section map[int]xref.XRefEntry) error {
	lex := lexer.NewLexer(ioat.NewReader(d.r, d.size, offset))
	p := parser.NewParser(lex).WithObjectLimit(d.objectLimit())
	obj, err := p.ParseObject(ctx)
	if err != nil {
		return fmt.Errorf("parsing hybrid xref stream object at offset %d: %w", offset, err)
	}

	stream, ok := obj.(ast.PdfStream)
	if !ok {
		return fmt.Errorf("expected xref stream at /XRefStm offset %d, got %T", offset, obj)
	}

	hybridEntries := make(map[int]xref.XRefEntry)
	if _, err := xref.ParseXRefStream(ctx, stream, hybridEntries, d.builtinFilters()); err != nil {
		return fmt.Errorf("parsing hybrid xref stream entries at offset %d: %w", offset, err)
	}

	for objNum, entry := range hybridEntries {
		if _, newer := d.xrefEntries[objNum]; newer {
			continue
		}
		section[objNum] = entry
	}

	return nil
}

// takeSection adds section to the index as [Document.mergeSection] does, and
// keeps the map: the caller must not use it afterwards. An index still empty
// takes the map itself, so a file of one section, the common case, builds its
// index once.
func (d *Document) takeSection(ctx context.Context, section map[int]xref.XRefEntry) error {
	// A done ctx goes to the merge, which reports it.
	if len(d.xrefEntries) == 0 && ctx.Err() == nil {
		d.xrefEntries = section
		return nil
	}
	return d.mergeSection(ctx, section)
}

// mergeSection adds to the index the entries of section, one classic
// cross-reference section, for object numbers no newer section defines.
//
// A section lists every object of a file, a million for a large one, and
// writing them into the index takes a large share of the open, so it checks
// ctx every [mergeCheckInterval] entries and returns ctx's error once ctx is
// done, with the index holding part of the section.
func (d *Document) mergeSection(ctx context.Context, section map[int]xref.XRefEntry) error {
	seen := 0
	for objNum, entry := range section {
		if seen%mergeCheckInterval == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("merging an xref section: %w", err)
			}
		}
		seen++
		if _, newer := d.xrefEntries[objNum]; !newer {
			d.xrefEntries[objNum] = entry
		}
	}
	return nil
}

// mergeCheckInterval is how many entries [Document.mergeSection] writes into
// the index between two checks of its context.
const mergeCheckInterval = 1024

// ValidateObjectHeaderFormat performs raw-byte validation of the indirect
// object header at offset, reporting the violations found in byte order.
//
// Resolution validates a header only when it misses the cache, so an object
// already resolved during open escapes the check. Callers that need every
// object judged, rather than whichever ones happened to be resolved, iterate
// the cross-reference entries and call this directly. See
// [Document.ValidateXRefTableFormat] for the same arrangement on xref tables.
//
// The spec requires: object number and generation number separated by a single
// white-space character, generation number and obj keyword separated by a
// single white-space character, obj followed by EOL, endobj preceded and
// followed by EOL. The whole object is read for its endobj, and once ctx is
// done the violations are those found until then.
//
// The rule (ISO 19005-2, 6.1.9 t1, ISO 19005-4, 6.1.8 t1) asks for "a single
// white-space character", any of the six [lexer.IsWhitespace] knows, not for a
// space.
//
// The findings are returned rather than recorded on the document so the
// caller records them once for the object, whatever the parse that follows
// them does.
//
// # Corpus evidence
//
//   - pdfjs colors.pdf: writes every header as "3\n0\nobj", which veraPDF
//     accepts.
func (d *Document) ValidateObjectHeaderFormat(ctx context.Context, offset int64, objNum int) []error {
	// Read enough bytes to cover the header: "NNNNNNNNN GGGGG obj\n" ≈ 25 bytes.
	var buf [40]byte
	// A short read, whatever cut it, is judged on the bytes it gave.
	n, err := d.r.ReadAt(buf[:], offset)
	if err != nil && err != io.EOF {
		d.Logger.Debug("reading an object header", slog.Int("object_number", objNum), slog.Any("err", err))
	}
	if n < 5 { // need at least "N G obj"
		return nil
	}
	data := buf[:n]

	var violations []error

	// Parse: <digits> <separator> <digits> <separator> "obj" <EOL>
	pos := 0

	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}
	if pos == 0 || pos >= len(data) {
		return nil // Can't parse, skip.
	}

	// Separator between object number and generation: one white-space character.
	if !lexer.IsWhitespace(data[pos]) {
		return append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj header %d: object number not followed by a white-space character (0x%02X)", objNum, data[pos])))
	}
	wsCount := 0
	for pos < len(data) && lexer.IsWhitespace(data[pos]) {
		wsCount++
		pos++
	}
	if wsCount > 1 {
		violations = append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj header %d: %d white-space characters between object number and generation (must be 1)", objNum, wsCount)))
	}

	genStart := pos
	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}
	if pos == genStart || pos >= len(data) {
		return violations
	}

	// Separator between generation and "obj": one white-space character.
	if !lexer.IsWhitespace(data[pos]) {
		return append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj header %d: generation not followed by a white-space character (0x%02X)", objNum, data[pos])))
	}
	wsCount = 0
	for pos < len(data) && lexer.IsWhitespace(data[pos]) {
		wsCount++
		pos++
	}
	if wsCount > 1 {
		violations = append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj header %d: %d white-space characters between generation and obj keyword (must be 1)", objNum, wsCount)))
	}

	if pos+3 > len(data) || string(data[pos:pos+3]) != "obj" {
		return violations // Not a valid object header, skip.
	}
	pos += 3

	// After "obj": must be followed by EOL marker (LF, CR, or CR+LF).
	if pos < len(data) {
		ch := data[pos]
		if ch != '\n' && ch != '\r' {
			violations = append(violations,
				parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj header %d: obj keyword not followed by EOL marker (0x%02X)", objNum, ch)))
		}
	}

	// Validate endobj: scan forward to find "endobj" and check it's
	// preceded by an EOL marker (LF or CR).
	return append(violations, d.validateEndobjFormat(ctx, offset, objNum)...)
}

// validateEndobjFormat scans the object body starting at offset to find
// "endobj" and validates it is preceded by an EOL marker. It returns the
// violations found.
//
// The scan stops at the next object the index placed when the document was
// opened ([Document.objectStarts]), so "endobj" literals embedded in a later
// object's strings cannot be found. The raw-byte augmentation can move and add
// entries after that, at whichever lookup first misses the index, and a window
// taken from the live index would make the verdict on an object depend on
// whether some earlier resolution had run it: a table the augmentation repairs
// can place an object inside the body of the one before it, and the scan of that
// one would end short of its own endobj until the augmentation moved the
// entry. An offset that misses the header of the object listed there is
// stepped over instead, as [Document.objectEnd] steps over it, and [endobjScan]
// still ends at the header the object really has.
//
// The EOL before endobj is judged whatever the object holds, as ISO 19005-2/3,
// 6.1.9 and ISO 19005-1 and -4, 6.1.8 require it of every indirect object.
// veraPDF 1.30.2 does not judge it for an object whose body is one or two
// integers, such as "8746 endobj": COSParser.nextObject reads the token after
// an integer to look for the R of a reference, so PDFParser.getObject has
// already consumed the endobj keyword when it tests the byte before it, and
// tests the whitespace after the keyword instead. That is a gap of veraPDF's
// parser, not a reading of the clause, so litho keeps reporting the object.
//
// # Corpus evidence
//
//   - pdfjs issue15096.pdf: supersedes object 264, whose abandoned copy ends
//     "endobj " and was reported as object 263's until the window stopped at
//     the next object header.
//   - facturx v2__correct_PHP_@gpFacturX_sample_*.pdf, the one file that name matches:
//     writes the /Length of three streams as "8746 endobj", and litho alone
//     reports ISO 19005-3, 6.1.9 t1 on it, the one rule-set difference of the
//     gate's facturx cell.
//   - pdfjs bug1011159.pdf, issue11004.pdf, issue1045.pdf and issue3566.pdf:
//     hold 58, 16, 1 and 1 such objects, the whole of litho's 6.1.9 t1 count
//     on each at PDF/A-2b, where veraPDF 1.30.2 reports none.
//   - All corpora: forcing the augmentation once a file is open moves 5
//     objects and adds 465 across 470 files, and every object judged at the
//     same offset before and after it reports the same findings, whether the
//     window comes from the live index or the opening one. No PDF/A-1b or
//     PDF/A-2b violation moves.
func (d *Document) validateEndobjFormat(ctx context.Context, offset int64, objNum int) []error {
	var scan endobjScan
	reach := d.endobjReach(offset, objNum)
	buf := make([]byte, min(reach, unboundedEndobjScanBytes))
	if err := scanRange(ctx, d.r, buf, offset, offset+reach, scan.visit); err != nil {
		// The bytes read before the failure are judged.
		d.Logger.Debug("reading an object body", slog.Int("object_number", objNum), slog.Any("err", err))
	}
	if !scan.found {
		return nil
	}

	var violations []error
	if scan.before != '\n' && scan.before != '\r' {
		violations = append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj %d: endobj not preceded by EOL marker (0x%02X)", objNum, scan.before)))
	}
	if !scan.ends && scan.after != '\n' && scan.after != '\r' {
		violations = append(violations,
			parser.NewFormatViolation(ErrObjectHeaderFormat, fmt.Sprintf("compliance: obj %d: endobj not followed by EOL marker (0x%02X)", objNum, scan.after)))
	}
	return violations
}

// endobjReach returns how many bytes from offset hold object objNum with its
// endobj: up to the next object the cross-reference table places, or to the
// end of the file after the last one.
//
// An object that neither gives an end, or whose own header is not at offset,
// gets [unboundedEndobjScanBytes]. The other reaches overlap nowhere, so
// scanning every object of a file reads the file once.
func (d *Document) endobjReach(offset int64, objNum int) int64 {
	left := max(0, d.size-offset)
	next, ok := d.nextObjectStart(d.objectStarts, offset)
	if ok {
		left = min(left, next-offset)
	}
	last := len(d.objectStarts) == 0 || d.objectStarts[len(d.objectStarts)-1].offset <= offset
	if left <= unboundedEndobjScanBytes || (ok || last) && d.headerMatchesAt(offset, objNum) {
		return left
	}
	return unboundedEndobjScanBytes
}

// endobjScan finds the endobj keyword that ends the object a scan starts at:
// the last one before the header of another object, since a string or a stream
// can hold the keyword too.
//
// The bytes scanned can hold another object. They end at the next offset the
// cross-reference table lists, which an incremental update can leave far past
// this object: a superseded definition keeps its bytes in the file but loses
// its entry, and its endobj must not be judged as this object's.
type endobjScan struct {
	found         bool
	before, after byte // The bytes around the keyword.
	ends          bool // Nothing follows the keyword.
}

// visit is the visit of [scanRange].
func (s *endobjScan) visit(c scanChunk) int {
	const keyword = "endobj"
	for from := 0; ; {
		i := bytes.Index(c.data[from:], []byte(keyword))
		if i < 0 {
			return max(0, from-1, len(c.data)-len(keyword))
		}
		at := from + i
		from = at + len(keyword)
		rest := c.data[from:]
		if at > 0 {
			s.found, s.ends, s.before = true, len(rest) == 0, c.data[at-1]
			if !s.ends {
				s.after = rest[0]
			}
		}
		// Step over the end-of-line (and any spaces a lax producer wrote)
		// separating this object from the next.
		next := bytes.TrimLeft(rest, " \t\r\n")
		header, cut := objectHeaderAt(next)
		if cut && !c.last {
			// The next chunk holds the keyword again with what follows.
			return max(0, at-1)
		}
		if header && len(next) < len(rest) {
			return scanDone
		}
	}
}

// objectHeaderAt reports whether data begins with "N G obj" (ISO 32000-1,
// 7.3.10), and whether data ends before it can tell.
func objectHeaderAt(data []byte) (header, cut bool) {
	for range 2 {
		rest := bytes.TrimLeft(data, "0123456789")
		if len(rest) == len(data) {
			return false, len(data) == 0
		}
		data = bytes.TrimLeft(rest, " \t\r\n")
		if len(data) == len(rest) {
			return false, len(rest) == 0
		}
	}
	if len(data) < len("obj") {
		return false, bytes.HasPrefix([]byte("obj"), data)
	}
	return bytes.HasPrefix(data, []byte("obj")), false
}

// ValidateXRefTableFormat performs raw-byte validation of a traditional xref
// table's format and returns the violations found, in byte order. It reads
// directly from the underlying io.ReaderAt to check byte-level formatting
// that the lenient lexer-based parser cannot detect.
//
// It reads the table to its end, as opening the document did, and keeps none of
// it. It returns once it holds more violations than
// [limits.MaxViolationsPerRule], which no report states in full.
//
// The findings belong to a table, not to an object, so they are returned to
// the caller instead of joining the per-object record. Handing them back also
// spares the caller from reading them back out of shared state that a
// concurrent resolution is still writing.
func (d *Document) ValidateXRefTableFormat(offset int64) []error {
	t := xrefTableScan{r: bufio.NewReader(ioat.NewReader(d.r, d.size, offset))}
	violations := t.violations()
	// A short read, whatever cut it, is judged on the bytes it gave.
	if t.err != nil && t.err != io.EOF {
		d.Logger.Debug("reading an xref table", slog.Int64("offset", offset), slog.Any("err", t.err))
	}
	return violations
}

// xrefTableScan reads the bytes of a cross-reference table in order.
type xrefTableScan struct {
	r   *bufio.Reader
	err error // What ended the reading.
}

// peek returns the next byte without reading past it, and reports false at the
// end of the data.
func (t *xrefTableScan) peek() (byte, bool) {
	b, err := t.r.Peek(1)
	if err != nil {
		t.err = err
		return 0, false
	}
	return b[0], true
}

// skip reads n bytes, and reports whether the data holds them.
func (t *xrefTableScan) skip(n int) bool {
	_, err := t.r.Discard(n)
	if err != nil {
		t.err = err
	}
	return err == nil
}

// skipByte reads the next byte if it is c, and reports whether it was.
func (t *xrefTableScan) skipByte(c byte) bool {
	b, ok := t.peek()
	return ok && b == c && t.skip(1)
}

// skipEOL reads one end-of-line marker, and reports whether there was one.
func (t *xrefTableScan) skipEOL() bool {
	if t.skipByte('\r') {
		t.skipByte('\n')
		return true
	}
	return t.skipByte('\n')
}

// number reads a run of digits. It returns how many there were and what they
// state, or -1 for a number that an int cannot hold.
func (t *xrefTableScan) number() (digits, value int) {
	for {
		b, ok := t.peek()
		if !ok || b < '0' || b > '9' {
			return digits, value
		}
		t.skip(1)
		digits++
		if value < 0 || value > (math.MaxInt-int(b-'0'))/10 {
			value = -1
			continue
		}
		value = value*10 + int(b-'0')
	}
}

// violations reads the table and returns what breaks its format.
//
// # Corpus evidence
//
//   - pdfjs filled-background.pdf: a comment of 100 KB stands between the rows of
//     the table, and the digits it ends with are no subsection header.
func (t *xrefTableScan) violations() []error {
	const keyword = "xref"
	head, err := t.r.Peek(len(keyword) + 1)
	if err != nil {
		t.err = err
		return nil
	}
	if !bytes.HasPrefix(head, []byte(keyword)) {
		return nil
	}
	t.skip(len(keyword))

	// After "xref": must be a single EOL marker. A carriage return alone is
	// accepted as one.
	if !t.skipEOL() {
		return []error{parser.NewFormatViolation(ErrXRefEOLMarkers, "compliance: xref keyword not followed by EOL")}
	}

	// The single EOL marker must be followed by the subsection header, whose
	// first byte is a digit. Anything else breaks the single EOL marker between
	// the keyword and the header (ISO 19005-1, 6.1.4 t2; ISO 19005-2, 6.1.4
	// t2), not the spacing inside the header (ISO 19005-1, 6.1.4 t1): veraPDF
	// reads one EOL marker after the keyword and fails xrefEOLMarkersComplyPDFA
	// when no digit follows it (PDFParser.parseXrefTable). Measured with
	// veraPDF 1.30 at PDF/A-1b and PDF/A-2b: a second EOL marker, a space or a
	// tab, a form feed or a NUL after the marker each fail that test, and so
	// does a table that holds no subsection at all, its trailer keyword
	// following the marker. The test is one verdict on the bytes between the
	// keyword and the header, so it is stated once.
	//
	// Whatever white space stands there is skipped: the subsection header scan
	// below would read no digits and stop at it, so this defect would mask a
	// defect in the header that follows.
	var violations []error
	if b, ok := t.peek(); ok && (b < '0' || b > '9') {
		msg := "compliance: xref keyword not followed by a subsection header"
		switch {
		case b == '\n' || b == '\r':
			msg = "compliance: xref keyword and subsection header separated by multiple EOL markers"
		case lexer.IsWhitespace(b):
			msg = "compliance: xref keyword and subsection header separated by extra whitespace"
		}
		violations = append(violations, parser.NewFormatViolation(ErrXRefEOLMarkers, msg))
		for ok && lexer.IsWhitespace(b) {
			t.skip(1)
			b, ok = t.peek()
		}
	}

	for len(violations) <= limits.MaxViolationsPerRule {
		// Subsection header: <digits> <SP> <digits> <EOL>. The start object
		// number and the count must be separated by a single SPACE (0x20).
		// Anything but a digit, the trailer keyword first of all, ends the
		// table.
		if digits, _ := t.number(); digits == 0 {
			break
		}
		b, ok := t.peek()
		if !ok {
			break
		}
		if b != ' ' {
			return append(violations,
				parser.NewFormatViolation(ErrXRefSubsectionSpacing, fmt.Sprintf("compliance: xref subsection header separator is not a single space (0x%02X)", b)))
		}
		spaces := 0
		for t.skipByte(' ') {
			spaces++
		}
		if spaces > 1 {
			violations = append(violations,
				parser.NewFormatViolation(ErrXRefSubsectionSpacing, fmt.Sprintf("compliance: xref subsection header has %d spaces between start and count (must be 1)", spaces)))
		}

		// The entries are skipped, 20 bytes each (ISO 32000-1, 7.5.4), and the
		// last one is checked to be one: rows of another length, or a comment
		// between them, leave the scan inside a row or the comment, whose
		// digits are no subsection header. A count whose entries take more
		// bytes than an int counts is more than any file holds.
		const (
			entryBytes = 20
			keywordAt  = len("0000000000 65535 ")
		)
		digits, count := t.number()
		if digits == 0 || count < 0 || count > math.MaxInt/entryBytes {
			break
		}
		t.skipEOL()
		if count == 0 {
			continue
		}
		if !t.skip((count-1)*entryBytes + keywordAt) {
			break
		}
		if b, ok := t.peek(); !ok || b != 'n' && b != 'f' || !t.skip(entryBytes-keywordAt) {
			break
		}
	}
	return violations
}
