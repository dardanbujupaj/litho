package writer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// maxObjStmObjects bounds how many objects one object stream carries. It is a
// packing choice, not spec-mandated: a reader must inflate and scan the whole
// stream to reach any object in it, so an unbounded stream turns a single
// object lookup into a large decode. 200 keeps each stream cheap to decode
// while still amortising the per-object "N 0 obj"/"endobj" overhead that
// packing exists to remove. Real producers sit in the same range.
const maxObjStmObjects = 200

// maxObjStmPayload bounds the uncompressed bytes in one object stream. It is
// an anti-DoS guard on the WRITE side mirroring the object-stream cache bound
// on the read side (limits.MaxObjStmCacheBytes): a document of unusually
// large dictionaries must not produce a single stream whose inflation dwarfs
// the file it came from. 8 MiB is far above any real dictionary population and
// still bounded.
const maxObjStmPayload = 8 << 20

// maxKeptBodies bounds the buffer [PackObjectStreams] keeps from one object
// stream to the next. 200 ordinary objects take some tens of KiB.
const maxKeptBodies = 1 << 20

// objStmFixedOverhead is what one object stream costs beyond its compressed
// payload: the "N 0 obj"/"endobj" wrapper, the "stream"/"endstream" keywords,
// and a dictionary carrying /Type, /N, /First, /Length and /Filter. Measured
// at just under 100 bytes for realistic object numbers, and rounded up so the
// packing decision errs toward leaving objects alone.
const objStmFixedOverhead = 110

// directCost returns what the given objects cost written directly, which is
// their serialized bodies plus each one's "N 0 obj\n" header and "\nendobj\n"
// trailer. bodiesLen already includes the one-byte separator each body
// carries inside an object stream, so the comparison slightly favours writing
// directly, which is the conservative direction.
func directCost(objNums []int, bodiesLen int) int {
	const wrapper = len(" 0 obj\n") + len("\nendobj\n")
	cost := bodiesLen
	var digits [20]byte // the longest int64, sign included
	for _, n := range objNums {
		cost += len(strconv.AppendInt(digits[:0], int64(n), 10)) + wrapper
	}
	return cost
}

// PackedObject records where one packed object landed.
type PackedObject struct {
	ObjNum      int
	ObjStmNum   int
	ObjStmIndex int
}

// packable reports whether obj, the object numbered objNum, may live inside
// an object stream. rootNum numbers the catalog, which stays an object of its
// own.
//
// ISO 32000-1, 7.5.7 excludes streams, since a stream cannot nest inside
// another, and requires every contained object to have generation 0. Object 0
// is the free-list head and never holds an object at all. The /Encrypt
// dictionary, which 7.5.7 excludes too, is allocated by the encryption that
// follows packing (see [Compact]), so it is never a candidate.
//
// The catalog is left out by choice. [WriteRewrite] raises its /Version once
// it knows whether the output carries a cross-reference stream or an AES
// crypt filter, and the encryption in between reads that entry: all of that
// happens after packing, and needs the catalog pending. It costs one object.
func packable(objNum, rootNum int, obj ast.PdfObject) bool {
	if objNum <= 0 || obj == nil || objNum == rootNum {
		return false
	}
	_, isStream := obj.(ast.PdfStream)
	return !isStream
}

// PackObjectStreams moves eligible objects out of the allocator's pending set
// and into newly allocated /Type /ObjStm streams, returning the placement of
// each packed object. Objects that cannot be packed are left untouched, the
// catalog trailer names among them (see [packable]).
//
// It runs before the document is encrypted, through [Compact]: the sweep that
// follows encrypts each object stream as one stream, which is how ISO
// 32000-1, 7.5.7 has the strings it holds encrypted, never separately. Run
// after the sweep, it would seal already encrypted strings inside a stream
// that is then encrypted again, so [Compact] refuses an encrypted document.
//
// An object stream is a PDF 1.5 construct, as is the cross-reference stream
// its type-2 entries require (ISO 32000-1, 7.5.7 and 7.5.8). [WriteRewrite]
// raises the version the output declares to match, so a document that must
// keep an earlier version is one the caller should not pack.
//
// Objects are packed in ascending object-number order so the output is
// deterministic, as the reproducible-output rule requires.
func PackObjectStreams(ctx context.Context, alloc *ObjAllocator, trailer ast.PdfDict) ([]PackedObject, error) {
	rootNum := 0
	if root, ok := trailer["Root"].(ast.PdfIndirectRef); ok {
		rootNum = root.ObjectNum
	}
	pending := alloc.Pending()

	candidates := make([]int, 0, len(pending))
	for num, obj := range pending {
		if packable(num, rootNum, obj) {
			candidates = append(candidates, num)
		}
	}
	// Packing a lone object spends a stream dictionary and a Flate header to
	// save one "N 0 obj"/"endobj" pair, which is a net loss. Two is the
	// smallest grouping that can win.
	if len(candidates) < 2 {
		return nil, nil
	}
	sort.Ints(candidates)

	var placements []PackedObject
	var b objStmBatch
	for start := 0; start < len(candidates); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+maxObjStmObjects, len(candidates))

		// The next stream takes the storage of the last one, unless large
		// objects grew it.
		if b.bodies.Cap() > maxKeptBodies {
			b = objStmBatch{}
		}
		b.reset()
		placed, consumed, err := writeOneObjStm(ctx, alloc, pending, &b, candidates[start:end])
		if err != nil {
			return nil, err
		}
		placements = append(placements, placed...)
		start += consumed
	}
	return placements, nil
}

// writeOneObjStm builds in b, which is empty, one object stream from as many of
// batch as fit within [maxObjStmPayload], removes those objects from pending,
// and reports their placements along with the number consumed. An object larger
// than the bound takes a stream of its own. Objects packing would not shrink
// stay pending, with no placement, and still count as consumed.
func writeOneObjStm(
	ctx context.Context,
	alloc *ObjAllocator,
	pending map[int]ast.PdfObject,
	b *objStmBatch,
	batch []int,
) (placed []PackedObject, consumed int, err error) {
	for _, objNum := range batch {
		limit := maxObjStmPayload
		if len(b.nums) == 0 {
			limit = math.MaxInt
		}
		err := b.add(ctx, objNum, pending[objNum], limit)
		if errors.Is(err, errObjStmFull) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
	}
	consumed = len(b.nums)
	stream, ok, err := b.stream(&alloc.deflate)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		// Report the objects actually judged, not the whole batch: the
		// payload bound can stop the loop early, and claiming the rest were
		// consumed would leave objects this call never looked at unpacked
		// for good. They stay pending either way, so declining costs only
		// the packing, never the object.
		return nil, consumed, nil
	}
	streamRef := alloc.Alloc(stream)

	placed = make([]PackedObject, 0, consumed)
	for i, objNum := range b.nums {
		delete(pending, objNum)
		placed = append(placed, PackedObject{
			ObjNum:      objNum,
			ObjStmNum:   streamRef.ObjectNum,
			ObjStmIndex: i,
		})
	}
	return placed, consumed, nil
}

// objStmBodies holds the serialized objects of an [objStmBatch]. It takes
// limit bytes and refuses the write that would pass them, so an object is
// never held whole to learn that it does not fit.
type objStmBodies struct {
	bytes.Buffer
	limit int
}

// Write appends p, or fails with [errObjStmFull] when p would pass the limit.
func (b *objStmBodies) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errObjStmFull
	}
	return b.Buffer.Write(p)
}

// WriteString appends s, or fails with [errObjStmFull] when s would pass the
// limit.
func (b *objStmBodies) WriteString(s string) (int, error) {
	if len(s) > b.limit-b.Len() {
		return 0, errObjStmFull
	}
	return b.Buffer.WriteString(s)
}

// objStmBatch gathers the objects of one object stream (ISO 32000-1, 7.5.7).
// Its zero value is an empty batch.
type objStmBatch struct {
	// nums are the numbers of the objects, and starts where the body of each
	// begins in bodies.
	nums   []int
	starts []int
	bodies objStmBodies
}

// add serializes obj, the object numbered objNum, at the end of the batch. It
// fails with [errObjStmFull], and leaves the batch as it was, when obj would
// take the bodies past limit bytes, the separator after it aside.
func (b *objStmBatch) add(ctx context.Context, objNum int, obj ast.PdfObject, limit int) error {
	start := b.bodies.Len()
	b.bodies.limit = limit
	if _, err := Serialize(ctx, &b.bodies, obj); err != nil {
		b.bodies.Truncate(start)
		return fmt.Errorf("serializing object %d for its object stream: %w", objNum, err)
	}
	// Objects are whitespace-delimited inside the payload: without a
	// separator two adjacent numeric objects lex as a single token.
	b.bodies.WriteByte('\n')
	b.nums = append(b.nums, objNum)
	b.starts = append(b.starts, start)
	return nil
}

// body returns the serialized object at index i. It is valid until the batch
// next changes.
func (b *objStmBatch) body(i int) []byte {
	end := b.bodies.Len()
	if i+1 < len(b.starts) {
		end = b.starts[i+1]
	}
	return b.bodies.Bytes()[b.starts[i] : end-1] // the separator aside
}

// reset empties the batch and keeps its storage.
func (b *objStmBatch) reset() {
	b.nums, b.starts = b.nums[:0], b.starts[:0]
	b.bodies.Reset()
}

// stream returns the object stream of the batch, compressed by d, and reports
// whether packing shrinks its objects: a batch it does not shrink is written
// directly.
//
// # Corpus evidence
//
//   - All corpora: two ~1 KB files of five objects each came out 42 bytes
//     LARGER packed, because the stream dictionary and Flate header cost more
//     than the "N 0 obj"/"endobj" wrappers they replace. The never-worse size
//     check declines such a batch.
func (b *objStmBatch) stream(d *Deflater) (ast.PdfStream, bool, error) {
	// Each header pair is the object number and the body's offset from
	// /First, so the offset is measured against the bodies alone and never
	// against the header that precedes them.
	const pair = len("1234567 1234567 ")
	header := make([]byte, 0, len(b.nums)*pair)
	for i, objNum := range b.nums {
		header = append(strconv.AppendInt(header, int64(objNum), 10), ' ')
		header = append(strconv.AppendInt(header, int64(b.starts[i]), 10), ' ')
	}

	compressed, err := d.deflateParts(header, b.bodies.Bytes())
	if err != nil {
		return ast.PdfStream{}, false, err
	}

	// Decline a batch that packing would not shrink. On a small batch the
	// stream dictionary and Flate header can cost more than the
	// "N 0 obj"/"endobj" wrappers they replace. Packing exists to shrink the
	// file, so never-worse matters more than packing everything.
	if len(compressed)+objStmFixedOverhead >= directCost(b.nums, b.bodies.Len()) {
		return ast.PdfStream{}, false, nil
	}
	return ast.NewStream(ast.PdfDict{
		"Type":   ast.PdfName("ObjStm"),
		"N":      ast.PdfInt(len(b.nums)),
		"First":  ast.PdfInt(len(header)),
		"Length": ast.PdfInt(len(compressed)),
		"Filter": ast.PdfName("FlateDecode"),
	}, compressed), true, nil
}
