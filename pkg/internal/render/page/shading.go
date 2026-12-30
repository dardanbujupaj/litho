package page

import (
	"container/list"
	"errors"
	"fmt"
	"image"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/render/raster"
	"github.com/gotenberg/litho/pkg/internal/render/shade"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// The pattern types: a tiling pattern (ISO 32000-1, 8.7.3.1, Table 75) and a
// shading pattern (8.7.4.2, Table 76).
const (
	patternTypeTiling  = 1
	patternTypeShading = 2
)

// resource returns the entry name of the resource category kind, nil when
// the resources hold none.
func (r *renderer) resource(s *scope, kind, name ast.PdfName) ast.PdfObject {
	dict, err := document.ResolveDict(r.ctx, r.doc, s.resources[kind])
	if err != nil || dict == nil {
		return nil
	}
	return dict[name]
}

// shading runs sh (ISO 32000-1, 8.7.4.2): it paints the named shading over
// the current clip, in the fill alpha (11.6.4.4).
func (r *renderer) shading(s *scope, op content.Operation) error {
	st := r.m.Current()
	if st.SkipExtraction || len(op.Operands) != 1 || r.clip().empty() || r.omits(models.RenderShadings) {
		return nil
	}
	name, ok := op.Operands[0].(ast.PdfName)
	if !ok || r.bounded(r.clipRect()) {
		return nil
	}
	obj := r.resource(s, "Shading", name)
	if obj == nil {
		r.skip("shading", fmt.Errorf("no /Shading resource %s", name))
		return nil
	}
	sh, err := r.compileShading(obj, nil)
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("shading", err)
		return nil
	}
	conv, paints := r.colorForObject(s, sh.ColorSpace())
	if !paints {
		return nil
	}
	toDevice := r.toDevice()
	bounds := r.clipReach()
	var visited int64
	defer func() { r.work.pixels(visited, costFill) }()
	if bounds.Empty() || !r.anyWithin(bounds) {
		return nil
	}
	err = r.paint(bounds, r.effectsOf(st, st.FillAlpha), func(v view, op surface.Opacity) error {
		mask, rect, err := r.clipIn(v, bounds, costClear)
		if err != nil {
			return err
		}
		t := shade.Target{Canvas: v.canvas, Clip: mask, ClipRect: rect, Opacity: op, Convert: conv, MaxVisits: r.budget, Visited: &visited}
		return meshError(sh.Paint(r.ctx, t, v.matrix(toDevice)))
	})
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("shading", err)
	}
	return nil
}

// meshError returns err, of a shading's painting, as one that ends the render
// for a mesh past the pixels it may visit.
func meshError(err error) error {
	if errors.Is(err, shade.ErrTooLarge) {
		return pastRenderPixels(err)
	}
	return err
}

// shadingCacheEntryBytes is what an entry of a [shadingCache] counts besides
// what its shading holds: the shading itself, its key and its place.
const shadingCacheEntryBytes = 1 << 10

// shadingKey names a compiled shading: the shading object, or the pattern that
// states it in its own dictionary.
type shadingKey struct {
	ref     ast.PdfIndirectRef
	pattern bool
}

// compiledShading is the outcome of compiling the shading key names.
type compiledShading struct {
	key     shadingKey
	shading *shade.Shading
	err     error
}

// size returns what c counts in a [shadingCache].
func (c compiledShading) size() int64 {
	if c.shading == nil {
		return shadingCacheEntryBytes
	}
	return shadingCacheEntryBytes + c.shading.Size()
}

// shadingCache keeps the shadings one render used last, and the errors of those
// that do not compile, limit bytes of them in all or the last one alone.
type shadingCache struct {
	entries map[shadingKey]*list.Element
	// recent holds a compiledShading for each entry, the last used first.
	recent      list.List
	held, limit int64
}

func newShadingCache(limit int64) *shadingCache {
	return &shadingCache{entries: make(map[shadingKey]*list.Element), limit: limit}
}

// get returns what is kept for key.
func (c *shadingCache) get(key shadingKey) (compiledShading, bool) {
	e, ok := c.entries[key]
	if !ok {
		return compiledShading{}, false
	}
	c.recent.MoveToFront(e)
	return e.Value.(compiledShading), true //nolint:errcheck,forcetypeassert // recent holds nothing else
}

// put keeps sh, which the cache does not hold, in place of those used longest ago.
func (c *shadingCache) put(sh compiledShading) {
	c.entries[sh.key] = c.recent.PushFront(sh)
	c.held += sh.size()
	for c.held > c.limit && c.recent.Len() > 1 {
		old := c.recent.Remove(c.recent.Back()).(compiledShading) //nolint:errcheck,forcetypeassert // as in get
		delete(c.entries, old.key)
		c.held -= old.size()
	}
}

// compileShading compiles the shading obj, pattern being the shading pattern that
// names it, nil without one. A shading of an object of its own, or of its
// pattern's, is compiled again only once others took its place ([shadingCache]).
// The numbers it is read from count in the work of the render, which one past a
// limit ends.
func (r *renderer) compileShading(obj, pattern ast.PdfObject) (*shade.Shading, error) {
	ref, kept := obj.(ast.PdfIndirectRef)
	key := shadingKey{ref: ref}
	if !kept {
		ref, kept = pattern.(ast.PdfIndirectRef)
		key = shadingKey{ref: ref, pattern: true}
	}
	if kept {
		if c, ok := r.shadings.get(key); ok {
			return c.shading, c.err
		}
	}
	sh, err := shade.New(r.ctx, r.doc, obj, r.components)
	if err != nil {
		err = pastDecoding(fmt.Errorf("compiling shading: %w", err))
	} else {
		r.work.pixels(sh.Read(), costFill)
	}
	if kept {
		r.shadings.put(compiledShading{key: key, shading: sh, err: err})
	}
	return sh, err
}

// patternFill paints cov with the pattern colour c (ISO 32000-1, 8.7.3.1). A
// shading pattern paints its shading through the pattern matrix, which maps
// into the default space of the stream the pattern resource belongs to; a
// tiling pattern paints its cells ([renderer.tilingFill]).
func (r *renderer) patternFill(s *scope, cov *raster.Coverage, c graphics.Color, a float64) error {
	if c.Pattern == "" {
		// 8.6.8: a Pattern space with no pattern selected paints nothing.
		return nil
	}
	obj := r.resource(s, "Pattern", ast.PdfName(c.Pattern))
	if obj == nil {
		r.skip("pattern", fmt.Errorf("no /Pattern resource %s", c.Pattern))
		return nil
	}
	pat, err := r.compilePattern(obj)
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("pattern", err)
		return nil
	}
	if pat == nil {
		return r.tilingFill(s, cov, c, a, obj)
	}
	conv, paints := r.colorForObject(s, pat.Shading().ColorSpace())
	if !paints {
		return nil
	}
	rect := image.Rect(cov.X, cov.Y, cov.X+cov.Width, cov.Y+cov.Height)
	var visited int64
	defer func() { r.work.pixels(visited, costFill) }()
	err = r.paint(rect, r.effectsOf(r.m.Current(), a), func(v view, op surface.Opacity) error {
		// The coverage of the shape stands for the clip, over the shape's own
		// pixels.
		area := rect.Intersect(image.Rect(v.x, v.y, v.x+v.canvas.Width, v.y+v.canvas.Height))
		if area.Empty() {
			return nil
		}
		// Over the whole shape, the coverage itself is the clip: a shading only
		// reads it.
		mask := &surface.Mask{Width: cov.Width, Height: cov.Height, A: cov.A}
		if area != rect {
			var err error
			if mask, err = surface.NewMask(area.Dx(), area.Dy(), r.budget); err != nil {
				return fmt.Errorf("%w: pattern coverage: %w", ErrTooLarge, err)
			}
			for y := area.Min.Y; y < area.Max.Y; y++ {
				from := (y-cov.Y)*cov.Width + area.Min.X - cov.X
				copy(mask.A[(y-area.Min.Y)*mask.Width:(y-area.Min.Y+1)*mask.Width], cov.A[from:from+area.Dx()])
			}
		}
		r.work.painted(mask.A, 1, costClear)
		t := shade.Target{Canvas: v.canvas, Clip: mask, ClipRect: area.Sub(image.Pt(v.x, v.y)), Opacity: op, Convert: conv, MaxVisits: r.budget, Visited: &visited}
		return meshError(pat.Fill(r.ctx, t, v.matrix(s.base)))
	})
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("pattern", err)
	}
	return nil
}

// compilePattern compiles a shading pattern, its shading as [renderer.compileShading]
// does, and returns nil for a tiling pattern.
func (r *renderer) compilePattern(obj ast.PdfObject) (*shade.Pattern, error) {
	resolved, err := document.ResolveObject(r.ctx, r.doc, obj)
	if err != nil {
		return nil, fmt.Errorf("resolving pattern: %w", err)
	}
	var dict ast.PdfDict
	switch v := resolved.(type) {
	case ast.PdfDict:
		dict = v
	case ast.PdfStream:
		dict = v.Dict
	default:
		return nil, fmt.Errorf("a pattern is a dictionary or a stream, got %T", resolved)
	}
	kind, err := document.ResolveInt(r.ctx, r.doc, dict["PatternType"])
	if err != nil {
		return nil, fmt.Errorf("pattern /PatternType: %w", err)
	}
	switch kind {
	case patternTypeTiling:
		return nil, nil // nil marks a tiling pattern, which the caller paints
	case patternTypeShading:
	default:
		return nil, fmt.Errorf("/PatternType %d is neither 1 nor 2", kind)
	}
	shading, present := dict["Shading"]
	if !present {
		return nil, errors.New("a shading pattern has no /Shading")
	}
	sh, err := r.compileShading(shading, obj)
	if err != nil {
		return nil, fmt.Errorf("compiling pattern: %w", err)
	}
	pat, err := shade.NewPatternOf(r.ctx, r.doc, dict, sh)
	if err != nil {
		return nil, fmt.Errorf("compiling pattern: %w", err)
	}
	return pat, nil
}
