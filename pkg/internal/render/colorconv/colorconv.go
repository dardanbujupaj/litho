package colorconv

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/icc"
	"github.com/gotenberg/litho/pkg/internal/graphics/image"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/recent"
)

// Converter converts the components of a colour in one colour space to sRGB
// channels in [0, 1]. It has the shape of the shading painter's converter,
// so a Converter serves a shading as it serves a fill.
type Converter interface {
	RGB(components []float64) (r, g, b float32)
}

// Options are what a colour's conversion depends on beyond its space and the
// resources in force.
type Options struct {
	// Intent is the rendering intent's PDF name, as the ri operator or an
	// ExtGState /RI sets it (ISO 32000-1, 8.6.5.8). "" and an unrecognised
	// name select relative colorimetric, the graphics state's initial intent.
	Intent string
	// BlackPointCompensation is the /UseBlackPtComp name of the graphics
	// state (ISO 32000-2, Table 57). "" and an unrecognised name select
	// /Default, the parameter's initial value.
	BlackPointCompensation string
	// Page is the page dictionary, whose /OutputIntents replace the
	// document's for that page (ISO 32000-2, 14.11.5). It may be nil.
	Page ast.PdfDict
	// Cache, when not nil, keeps converters across calls, so a space
	// selected many times is read once. It serves one page: it keys on the
	// space, the intent and the default spaces of the resources, not on Page.
	Cache *Cache
}

// For returns the converter of the colour space space, painted with the
// resource dictionary resources, whose /DefaultGray, /DefaultRGB and
// /DefaultCMYK stand in for the device spaces (ISO 32000-1, 8.6.5.6): the
// page's for page content, a form's, pattern's or appearance's own for its
// content, a transparency group's for the group.
//
// A Pattern space converts the colour of an uncoloured pattern, in its base
// space (8.7.3.3); one without a base returns [ErrPattern]. A Separation or
// DeviceN space over the colorant None only returns [ErrPaintsNothing]. An
// unresolved space returns [ErrUnresolved], and one that cannot be converted
// an error wrapping [ErrUnsupported].
func For(ctx context.Context, doc *document.Document, space graphics.ColorSpace, resources ast.PdfDict, opts Options) (Converter, error) {
	switch space.Family {
	case "":
		return nil, fmt.Errorf("%w: resource %q", ErrUnresolved, space.Resource)
	case graphics.FamilyPattern:
		if space.Base == nil {
			return nil, ErrPattern
		}
		return For(ctx, doc, *space.Base, resources, opts)
	}
	obj := space.Object
	if obj == nil {
		obj = familyName(space.Family)
	}
	return ForObject(ctx, doc, obj, resources, opts)
}

// familyName returns family as a name object. A family named directly, as by g,
// rg and k, leaves a space without one on every path and glyph painted in it:
// boxing a constant allocates nothing, where boxing family would.
func familyName(family string) ast.PdfObject {
	switch family {
	case graphics.FamilyDeviceGray:
		return ast.PdfName(graphics.FamilyDeviceGray)
	case graphics.FamilyDeviceRGB:
		return ast.PdfName(graphics.FamilyDeviceRGB)
	case graphics.FamilyDeviceCMYK:
		return ast.PdfName(graphics.FamilyDeviceCMYK)
	}
	return ast.PdfName(family)
}

// ForObject returns the converter of the colour space object obj, a family
// name or a colour space array as a shading's or an image's /ColorSpace
// holds it, under the same rules as [For]. A Pattern space returns
// [ErrPattern]: a shading or an image cannot be in one.
func ForObject(ctx context.Context, doc *document.Document, obj ast.PdfObject, resources ast.PdfDict, opts Options) (Converter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if isPattern(ctx, doc, obj) {
		return nil, ErrPattern
	}
	bpc, _ := icc.ParseBPC(opts.BlackPointCompensation) // an unrecognised name reads as /Default
	intent := icc.ParseIntent(opts.Intent).WithBPC(bpc)
	// On the stack: a cache hit, one per painted glyph, then allocates nothing for
	// a space written as a name or a reference.
	var buf [maxWrittenKey]byte
	var key []byte
	if opts.Cache != nil {
		key = cacheKey(ctx, doc, buf[:0], obj, resources, intent)
		if e, ok := opts.Cache.get(key); ok {
			return e.conv, e.err
		}
	}
	conv, size, err := build(ctx, doc, obj, resources, opts.Page, intent)
	if opts.Cache == nil {
		return conv, err
	}
	if opts.Cache.Built != nil {
		opts.Cache.Built(size)
	}
	if ctx.Err() == nil {
		opts.Cache.put(key, cacheEntry{conv: conv, err: err}, size)
	}
	return conv, err
}

// build reads the space through the image decoder's colour reading, and returns
// with the converter about how many bytes it holds beside its table of colours.
func build(ctx context.Context, doc *document.Document, obj ast.PdfObject, resources, page ast.PdfDict, intent icc.Intent) (Converter, int64, error) {
	sc, err := image.NewSampleColor(ctx, doc, obj, resources, page, intent)
	if err != nil {
		return nil, 0, err
	}
	if sc.PaintsNothing() {
		return nil, 0, ErrPaintsNothing
	}
	return newConverter(doc.Logger, sc), sc.Size(), nil
}

// isPattern reports a Pattern space, named or as an array.
func isPattern(ctx context.Context, doc *document.Document, obj ast.PdfObject) bool {
	resolved, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		return false
	}
	switch v := resolved.(type) {
	case ast.PdfName:
		return v == graphics.FamilyPattern
	case ast.PdfArray:
		if len(v) == 0 {
			return false
		}
		family, err := document.ResolveName(ctx, doc, v[0])
		return err == nil && family == graphics.FamilyPattern
	}
	return false
}

// memoBits sizes the table a converter remembers colours in: 4096 slots, 128
// KiB on a 64-bit platform. Anti-DoS guard, not spec-mandated: the table is
// direct-mapped and never grows, so a page of a million distinct colours
// costs a million conversions and no memory, while the few hundred colours
// of a real page all fit.
const memoBits = 12

// memoBytes is what the table takes, a slot and its key: a [Cache] counts it for
// each space, though one that converts no colour never makes it.
const memoBytes = (32 + 8) << memoBits

// memoSlot is one remembered colour: the quantised samples and their sRGB.
type memoSlot struct {
	key     string
	r, g, b float32
}

// converter converts colours through a [image.SampleColor], remembering the
// colour last converted in each slot of a direct-mapped table keyed on the
// quantised samples.
type converter struct {
	logger *slog.Logger
	mu     sync.Mutex
	sc     *image.SampleColor
	buf    []byte
	memo   []memoSlot
	failed bool
}

func newConverter(logger *slog.Logger, sc *image.SampleColor) *converter {
	return &converter{logger: logger, sc: sc, buf: make([]byte, sc.Components())}
}

// RGB converts one colour. Components beyond the space's count are ignored,
// missing ones read as the low end of their range, and every component is
// clipped to its range (ISO 32000-1, 8.6). A tint transform that fails to
// evaluate paints black, logged once at Debug.
func (c *converter) RGB(components []float64) (r, g, b float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sc.Samples(components, c.buf)
	if c.memo == nil {
		c.memo = make([]memoSlot, 1<<memoBits)
	}
	// FNV-1a over the samples, folded to the table's size.
	h := uint64(14695981039346656037)
	for _, v := range c.buf {
		h = (h ^ uint64(v)) * 1099511628211
	}
	slot := &c.memo[h>>(64-memoBits)]
	if slot.key == string(c.buf) && slot.key != "" {
		return slot.r, slot.g, slot.b
	}
	px, err := c.sc.Convert(c.buf)
	if err != nil && !c.failed {
		c.failed = true
		c.logger.Debug("evaluating a tint transform for a colour; painting black", slog.Any("err", err))
	}
	*slot = memoSlot{
		key: string(c.buf),
		r:   float32(px.R) / 255,
		g:   float32(px.G) / 255,
		b:   float32(px.B) / 255,
	}
	return slot.r, slot.g, slot.b
}

// DefaultCacheBytes is the [Cache.Limit] of a cache that sets none, a quarter of
// the default [models.Limits.MaxStreamBytes].
const DefaultCacheBytes = limits.DefaultMaxStreamBytes / 4

// entryBytes is what a kept space counts besides its converter: its key and the
// cache's own bookkeeping.
const entryBytes = 1 << 10

// Cache keeps the converters [For] and [ForObject] build, failures included,
// for one page. The zero value is ready to use, and a Cache is safe for
// concurrent use.
type Cache struct {
	// Limit is about how many bytes the converters kept hold in all, 0 for
	// [DefaultCacheBytes]. Those used longest ago give way, and are built again at
	// their next use, which costs time, never another colour.
	Limit int64
	// Built, when not nil, is told about how many bytes each space the cache does
	// not hold was read from, so that its caller counts reading spaces that take
	// each other's place.
	Built func(bytes int64)

	mu     sync.Mutex
	recent recent.Cache[string, cacheEntry]
}

type cacheEntry struct {
	conv Converter
	err  error
}

func (c *Cache) get(key []byte) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return recent.GetWritten(&c.recent, key)
}

// put keeps e, which holds size bytes, under key, unless another call kept the
// same space meanwhile.
func (c *Cache) put(key []byte, e cacheEntry, size int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := recent.GetWritten(&c.recent, key); ok {
		return
	}
	c.recent.Put(string(key), e, entryBytes+memoBytes+size, cmp.Or(c.Limit, DefaultCacheBytes))
}

// maxWrittenKey is the longest key a space is kept under as [cacheKey] writes it:
// that of a space named by a reference or a short array, with three default
// spaces, fits. A longer one, as that of a space written out with its colour
// table, is kept under its SHA-256 digest.
const maxWrittenKey = 128

// cacheKey appends to key what a conversion depends on: the intent, with the
// black point compensation choice it carries, the space as written, and the
// default colour spaces of the resources, which may stand in for the space or
// its base. It returns the digest of what passes [maxWrittenKey], after a byte no
// intent begins with.
func cacheKey(ctx context.Context, doc *document.Document, key []byte, obj ast.PdfObject, resources ast.PdfDict, intent icc.Intent) []byte {
	key = strconv.AppendInt(key, int64(intent), 10)
	key = appendSpace(append(key, '|'), obj)
	if resources != nil {
		spaces, err := document.ResolveDict(ctx, doc, resources["ColorSpace"])
		if err == nil && spaces != nil {
			for _, name := range []ast.PdfName{"DefaultGray", "DefaultRGB", "DefaultCMYK"} {
				if def, ok := spaces[name]; ok {
					key = append(append(key, '|'), name.String()...)
					key = appendSpace(append(key, '='), def)
				}
			}
		}
	}
	if len(key) > maxWrittenKey {
		digest := sha256.Sum256(key)
		return append(append(key[:0], '#'), digest[:]...)
	}
	return key
}

// appendSpace appends obj.String(), or <nil> for a nil obj. It names the two
// common types so that their strings stay off the heap.
func appendSpace(key []byte, obj ast.PdfObject) []byte {
	switch v := obj.(type) {
	case nil:
		return append(key, "<nil>"...)
	case ast.PdfName:
		return append(key, v.String()...)
	case ast.PdfIndirectRef:
		return append(key, v.String()...)
	}
	return append(key, obj.String()...)
}
