package metafile

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// r2XorPen is the binary raster operation that combines the pen or brush
// and the destination by exclusive or ([MS-WMF] 2.1.1.2).
const r2XorPen = 7

// xorMask follows the fills an application clips to a shape with no clip:
// it fills an area under R2_XORPEN, paints the shape black over it, and
// fills the area again alike. The second pass undoes the first around the
// shape, and leaves its colours alone on the black, where 0 xor c is c.
// [player.followXOR] draws that as the fills clipped to the shape.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/tdf136841.docx: Word prints an arrow in a
//     gradient of 79 fills, which its EMF draws twice under R2_XORPEN around
//     the arrow in black, as the arrow alone.
type xorMask struct {
	// before is the output before the first fill, and last the fragments
	// added when the latest step was drawn.
	before emitter
	last   int
	clip   *clip
	// first is the fills of the first pass, mask the shape, and again how
	// many fills of the second pass matched.
	first []*typeset.Path
	mask  *typeset.Path
	again int
}

// followXOR takes the path just painted under the context's raster
// operation into p.xor, before being the output without it. Once the second
// pass is complete, it puts the clipped fills in the place of the three
// steps. Exclusive or of any other shape is drawn as a copy, with a warning.
func (p *player) followXOR(path *typeset.Path, before emitter) {
	x := &p.xor
	if x.last != before.count {
		p.endXOR()
	}
	flat := path.Fill != nil && path.Fill.Tiling == nil && path.Fill.Shading == nil
	switch {
	case flat && p.dc.rop2 == r2XorPen && path.Stroke == nil:
		if x.mask != nil && sameFill(path, x.first[x.again]) && sameClip(p.dc.clip, x.clip) {
			if x.again++; x.again == len(x.first) {
				p.maskXOR()
			}
			break
		}
		if x.mask != nil || x.clip != p.dc.clip {
			p.endXOR()
		}
		if len(x.first) == 0 {
			x.before, x.clip = before, p.dc.clip
		}
		x.first = append(x.first, path)
	case flat && p.dc.rop2 == r2CopyPen && x.first != nil && x.mask == nil && black(path) && (p.dc.clip == nil || sameClip(p.dc.clip, x.clip)):
		x.mask = path
	default:
		p.endXOR()
		p.checkROP2()
	}
	x.last = p.out.count
}

// maskXOR replaces what the two passes and the shape between them drew by
// the first pass clipped to the shape. The shape's outline, a pixel wide,
// is left out of the clip.
func (p *player) maskXOR() {
	x := p.xor
	p.xor = xorMask{}
	content := make([]typeset.Fragment, len(x.first))
	for i, f := range x.first {
		content[i] = f
	}
	p.out.rewind(x.before)
	at := p.dc.clip
	p.dc.clip = x.clip
	p.emit(&typeset.Group{Transform: typeset.Identity, Clip: &typeset.Path{Ops: x.mask.Ops, Fill: &typeset.Fill{Rule: x.mask.Fill.Rule}}, Content: content})
	p.dc.clip = at
}

// endXOR ends the steps followed, whose fills stay drawn as copies.
func (p *player) endXOR() {
	if p.xor.first != nil {
		p.approximatedROP2(r2XorPen)
	}
	p.xor = xorMask{}
}

// black reports a path of a black fill whose outline, if any, is black.
func black(path *typeset.Path) bool {
	return path.Fill.Color == typeset.Black && (path.Stroke == nil || path.Stroke.Color == typeset.Black)
}

// sameFill reports whether the flat fills a and b paint alike.
func sameFill(a, b *typeset.Path) bool {
	return a.Fill.Color == b.Fill.Color && a.Fill.Rule == b.Fill.Rule && slices.Equal(a.Ops, b.Ops)
}

// sameClip reports whether the clips a and b cut alike: the same clip, or
// two of one rectangle.
func sameClip(a, b *clip) bool {
	if a == b {
		return true
	}
	return a != nil && b != nil && a.path == b.path && a.rect != nil && b.rect != nil && *a.rect == *b.rect
}
