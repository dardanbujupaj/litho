package writer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxCopyDepth bounds how many references, arrays and dictionaries inside one
// another a copy enters before it defers the objects they reference. The file
// sets how long a chain of references is, and a goroutine stack that runs out
// ends the process, which no recover catches. Nothing is left out past it: the
// objects deferred are copied before the copy returns, and take later numbers
// than a copy that entered them would give. A copy this deep holds 16 MB of
// stack at most, and as much again when its last object nests as deep as the
// parser reads.
const maxCopyDepth = 1 << 14

// Copier deep-copies objects from a source document, renumbering all indirect
// references. Streams are copied as raw bytes without decoding/re-encoding.
//
// A Copier is not safe for concurrent use, and neither are copiers that share
// an [ObjAllocator].
type Copier struct {
	src       *document.Document
	allocator *ObjAllocator
	mapping   map[int]int // src objNum -> dst objNum
	overrides map[int]ast.PdfObject
	// late gives the overrides worked out as the copier comes to an object, nil
	// for none (see [Copier.WithLateOverrides]).
	late func(objNum int) (ast.PdfObject, bool)
	// stoodIn holds the source objects [Copier.MapTo] stood an output object
	// in for, which the copier never copied.
	stoodIn map[int]bool
	// depth counts the references, arrays and dictionaries the copy under way
	// is inside.
	depth int
	// deferred holds the objects the copy under way met at [maxCopyDepth], which
	// it copies before it returns.
	deferred []deferredCopy
}

// deferredCopy is a source object whose copy has its number and yet no content.
type deferredCopy struct {
	src, dst ast.PdfIndirectRef
}

// NewCopier creates a Copier that copies objects from src into the allocator's
// namespace.
func NewCopier(src *document.Document, allocator *ObjAllocator) *Copier {
	return &Copier{
		src:       src,
		allocator: allocator,
		mapping:   make(map[int]int),
		stoodIn:   make(map[int]bool),
	}
}

// WithOverrides registers pre-patched versions of source objects. When
// the copier is asked to copy an indirect reference whose object number
// appears in overrides, it copies that object instead of the one
// persisted in the source document. The copier keeps the map, not a copy of
// it. Returns the copier for chaining.
func (c *Copier) WithOverrides(overrides map[int]ast.PdfObject) *Copier {
	c.overrides = overrides
	return c
}

// WithLateOverrides registers overrides that are worked out when the copier
// comes to an object [Copier.WithOverrides] names none for: late returns the
// object to copy in place of source object objNum, and false to copy the
// source's own. It answers the same each time. A caller uses it for objects
// the copy may never reach, whose overrides would cost a walk of the whole
// source. Returns the copier for chaining.
func (c *Copier) WithLateOverrides(late func(objNum int) (ast.PdfObject, bool)) *Copier {
	c.late = late
	return c
}

// Override returns the object the copier copies in place of source object
// objNum, and false when it copies the source's own (see
// [Copier.WithOverrides] and [Copier.WithLateOverrides]).
func (c *Copier) Override(objNum int) (ast.PdfObject, bool) {
	obj, ok := c.overrides[objNum]
	if !ok && c.late != nil {
		return c.late(objNum)
	}
	return obj, ok
}

// Mapping exposes the src-to-dst object number map assembled during the
// copy pass. Callers use it to translate references allocated in the
// source namespace into the destination namespace after copy completes.
// It holds the entries [Copier.MapTo] recorded too. It is the copier's own
// map: don't modify it.
func (c *Copier) Mapping() map[int]int {
	return c.mapping
}

// MapTo records dst as the copy of source object srcObjNum: every reference to
// it the copier meets is rewritten to dst, and the object itself is never
// copied. It stands one object of the output in for one of the source, as a
// page insertion stands the target's structure element in for the root of the
// source's structure tree. A mapping the copier already holds is replaced, so
// call it before the copy that should honour it.
func (c *Copier) MapTo(srcObjNum int, dst ast.PdfIndirectRef) {
	c.mapping[srcObjNum] = dst.ObjectNum
	c.stoodIn[srcObjNum] = true
}

// StandsIn reports whether [Copier.MapTo] stood an output object in for source
// object srcObjNum, so the object [Copier.Mapping] gives for it is not one the
// copier wrote.
func (c *Copier) StandsIn(srcObjNum int) bool {
	return c.stoodIn[srcObjNum]
}

// CopyRef resolves an indirect reference from the source document, deep-copies
// the object graph, and returns the new reference in the destination namespace.
// An object the source lacks or damages is copied as null. CopyRef fails when
// ctx is done, and for an object past a limit, which is sound: the copy would
// lose it without a word.
func (c *Copier) CopyRef(ctx context.Context, ref ast.PdfIndirectRef) (ast.PdfIndirectRef, error) {
	dstRef, err := c.copyRef(ctx, ref)
	return dstRef, c.finish(ctx, err)
}

// finish copies the objects the copy that returned err deferred, those they
// defer in turn included, and returns the first error. A copy that failed
// leaves them null, as it leaves every object it never came to.
func (c *Copier) finish(ctx context.Context, err error) error {
	for err == nil && len(c.deferred) > 0 {
		o := c.deferred[0]
		c.deferred = c.deferred[1:]
		err = c.fill(ctx, o.src, o.dst)
	}
	c.deferred, c.depth = nil, 0
	return err
}

// copyRef is [Copier.CopyRef] within a copy under way: past [maxCopyDepth] it
// gives the copy its number and defers its content to [Copier.finish].
func (c *Copier) copyRef(ctx context.Context, ref ast.PdfIndirectRef) (ast.PdfIndirectRef, error) {
	if dstNum, ok := c.mapping[ref.ObjectNum]; ok {
		return ast.PdfIndirectRef{ObjectNum: dstNum, GenNum: 0}, nil
	}

	// Reserve a destination object number first (before resolving) to handle
	// circular references.
	dstRef := c.allocator.Alloc(ast.PdfNull{}) // placeholder
	c.mapping[ref.ObjectNum] = dstRef.ObjectNum
	if c.depth >= maxCopyDepth {
		c.deferred = append(c.deferred, deferredCopy{src: ref, dst: dstRef})
		return dstRef, nil
	}
	return dstRef, c.fill(ctx, ref, dstRef)
}

// fill writes the copy of source object ref at dst.
func (c *Copier) fill(ctx context.Context, ref, dst ast.PdfIndirectRef) error {
	c.depth++
	defer func() { c.depth-- }()

	// Prefer a caller-supplied override of the source object so
	// remediation-stage patches flow through the copier intact.
	var srcObj ast.PdfObject
	if override, ok := c.Override(ref.ObjectNum); ok {
		srcObj = override
	} else {
		var err error
		srcObj, err = c.src.Resolve(ctx, ref)
		if err != nil {
			// Cancellation and deadline errors must abort the whole rewrite;
			// never mask them as a recovered object.
			if ctx.Err() != nil {
				return err
			}
			if limits.Field(err) != "" {
				return fmt.Errorf("copying object %d: %w", ref.ObjectNum, err)
			}
			// A source object that is missing (ISO 32000-1 §7.3.10: a reference
			// to an absent object is the null object) or that fails to resolve,
			// such as a damaged or garbage object (`7 0 obj 10P1 endobj`), is
			// copied as null rather than aborting the whole rewrite, so the rest
			// of the document still round-trips. The placeholder at dst is
			// already null.
			if errors.Is(err, document.ErrObjectNotFound) {
				c.src.Logger.Debug("copier: dangling reference copied as null",
					slog.Int("obj", ref.ObjectNum))
			} else {
				c.src.Logger.Debug("copier: unresolved source object copied as null",
					slog.Int("obj", ref.ObjectNum), slog.Any("err", err))
			}
			return nil
		}
	}

	copied, err := c.copyObject(ctx, srcObj)
	if err != nil {
		return err
	}

	// Replace the placeholder.
	c.allocator.AllocAt(dst.ObjectNum, copied)
	return nil
}

// CopyObject deep-copies a PDF object, renumbering all indirect references.
func (c *Copier) CopyObject(ctx context.Context, obj ast.PdfObject) (ast.PdfObject, error) {
	copied, err := c.copyObject(ctx, obj)
	if err = c.finish(ctx, err); err != nil {
		return nil, err
	}
	return copied, nil
}

// copyObject is [Copier.CopyObject] within a copy under way (see
// [Copier.copyRef]).
func (c *Copier) copyObject(ctx context.Context, obj ast.PdfObject) (ast.PdfObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	switch v := obj.(type) {
	case nil:
		return ast.PdfNull{}, nil
	case ast.PdfNull, ast.PdfBool, ast.PdfInt, ast.PdfReal, ast.PdfName, ast.PdfString:
		return v, nil // immutable scalars
	case ast.PdfIndirectRef:
		ref, err := c.copyRef(ctx, v)
		if err != nil {
			return nil, err
		}
		return ref, nil
	case ast.PdfArray:
		return c.copyArray(ctx, v)
	case ast.PdfDict:
		return c.copyDict(ctx, v)
	case ast.PdfStream:
		return c.copyStream(ctx, v)
	default:
		return nil, fmt.Errorf("unsupported object type %T", obj)
	}
}

func (c *Copier) copyArray(ctx context.Context, arr ast.PdfArray) (ast.PdfArray, error) {
	c.depth++
	result := make(ast.PdfArray, len(arr))
	for i, elem := range arr {
		copied, err := c.copyObject(ctx, elem)
		if err != nil {
			return nil, err
		}
		result[i] = copied
	}
	c.depth--
	return result, nil
}

func (c *Copier) copyDict(ctx context.Context, d ast.PdfDict) (ast.PdfDict, error) {
	c.depth++
	result := make(ast.PdfDict, len(d))
	// Walk keys in a stable order. copyDict recurses into child refs that
	// allocate new dst object numbers in traversal order; without a fixed
	// order the dst numbering differs run-to-run, which makes byte-level
	// diffing of full-rewrite output impossible and hides real regressions.
	// The keys of an ordinary dictionary stay on the stack. The array is small:
	// each level of the recursion holds one.
	var buf [8]ast.PdfName
	for _, k := range appendSortedKeys(buf[:0], d) {
		copied, err := c.copyObject(ctx, d[k])
		if err != nil {
			return nil, err
		}
		result[k] = copied
	}
	c.depth--
	return result, nil
}

func (c *Copier) copyStream(ctx context.Context, s ast.PdfStream) (ast.PdfStream, error) {
	// Copy the dict (renumbering refs inside it).
	newDict, err := c.copyDict(ctx, s.Dict)
	if err != nil {
		return ast.PdfStream{}, err
	}

	// Copy raw bytes without decoding. The stream's Bytes method reads
	// lazily from the source document.
	return ast.NewLazyStream(newDict, c.copyLoader(s)), nil
}

// copyLoader returns the loader the copy of s reads its raw bytes through.
//
// The parser's loader keeps the bytes it reads for as long as the stream, or
// a copy of it, lives, and a copy lives in the allocator until the output is
// written: through it, a merge or a full rewrite would hold every copied
// stream's data at once, its peak growing with the pages written. The copies an
// allocator makes keep their bytes up to the bound a source's parsed objects
// may hold, [limits.MaxObjectCacheBytes], their data counted at the length
// the file gives it, as that cache counts it; past it, a copy reads its bytes
// from the source each time they are asked for and keeps none
// ([ast.PdfStream.UnkeptLoader]). Which copies keep depends on the document,
// the limits and the order of the copy alone, and the bytes are the same
// either way, so the output is too.
func (c *Copier) copyLoader(s ast.PdfStream) func(context.Context) ([]byte, error) {
	size := s.DataSize()
	if c.allocator.keptCopyBytes+size <= limits.MaxObjectCacheBytes(c.src.Limits()) {
		c.allocator.keptCopyBytes += size
		return s.Bytes
	}
	return s.UnkeptLoader()
}
