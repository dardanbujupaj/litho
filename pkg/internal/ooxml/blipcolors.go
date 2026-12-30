package ooxml

import (
	"context"
	"fmt"
	"image"
	imgcolor "image/color"
	"math"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// BlipColors returns the picture pic with the colour changes of
// its blip applied, in the order the blip lists them: a colour change
// (ECMA-376 Part 1, 20.1.8.16 clrChange) paints every pixel of the
// clrFrom colour in the clrTo colour, its alpha included, a pixel
// matching by its red, green and blue alone unless useA asks for its
// alpha too; a colour replacement (20.1.8.18 clrRepl) paints every pixel
// in its colour, the pixel's alpha kept; a tint (20.1.8.60 tint) moves
// each pixel's hue amt of the way toward hue, the short way round the
// circle, its saturation and lightness kept. A vector picture has its flat
// colours changed as pixels of those colours are ([TonedVector]). color
// resolves the colour a container element holds. It returns pic itself
// when the blip asks for none of them, or pic does not decode or its
// recoloured copy does not encode, or ctx ends while it recolours, or the
// budget refuses the bitmap, which stops the conversion, or the
// recoloured pictures of the conversion reach their pixels
// ([BlipMemo.TakePixels]). More than blipPassChanges changes count the
// picture's pixels once for each as many. A picture memo has recoloured
// under the same changes before is not recoloured again.
//
// # Corpus evidence
//
//   - litho/pptx: picture-color-effects prints in PowerPoint its picture
//     of a red, a green and a blue band under a clrChange from DC2828 to
//     DC2828 at alpha 0 with the red band gone, the slide showing
//     through; its picture under a clrRepl of C00000 as the picture's
//     shape, every opaque pixel C00000; its picture under a tint of hue
//     60 degrees and amt 60% with its blue sky green and its green grass
//     olive, each hue 60% of the way to yellow.
//   - openxmlsdk/xlsx O15Conformance/XL/WebExtension/Bing.xlsx and
//     Youtube.xlsx: the fallback picture of a web extension, a logo on
//     black under a clrChange from black to black of alpha 0, prints on
//     the sheet's white.
//   - libreoffice/pptx sd/tdf113163.pptx: an EMF picture under a clrChange
//     from white to white of alpha 0 prints the slide's black through its
//     white ground.
func BlipColors(ctx context.Context, memo *BlipMemo, pic *layout.Picture, blip *Element, color func(*Element) (css.Color, bool)) *layout.Picture {
	if pic == nil || pic.Source == nil && pic.Vector == nil || blip == nil {
		return pic
	}
	var changes strings.Builder
	var steps []func(imgcolor.NRGBA) imgcolor.NRGBA
	for _, k := range blip.Kids() {
		if k.Space != NSA {
			continue
		}
		switch k.Local {
		case "clrChange":
			from, ok := color(k.Child(NSA, "clrFrom"))
			if !ok {
				continue
			}
			to, ok := color(k.Child(NSA, "clrTo"))
			if !ok {
				continue
			}
			want, put := colorOfPixel(from), colorOfPixel(to)
			useA := OnOff(attrOr(k, "useA"), false)
			fmt.Fprintf(&changes, "c%v%v%v;", want, put, useA)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				if c.R == want.R && c.G == want.G && c.B == want.B && (!useA || c.A == want.A) {
					return put
				}
				return c
			})
		case "tint":
			hue, okH := Int(attrOr(k, "hue"))
			amt, okA := Int(attrOr(k, "amt"))
			if !okH || !okA || amt == 0 {
				continue
			}
			to := math.Mod(float64(hue)/21600000, 1)
			if to < 0 {
				to++
			}
			share := max(-1, min(float64(amt)/100000, 1))
			fmt.Fprintf(&changes, "t%v,%v;", to, share)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return tinted(c, to, share)
			})
		case "clrRepl":
			to, ok := color(k)
			if !ok {
				continue
			}
			put := colorOfPixel(to)
			fmt.Fprintf(&changes, "r%v;", put)
			steps = append(steps, func(c imgcolor.NRGBA) imgcolor.NRGBA {
				return imgcolor.NRGBA{R: put.R, G: put.G, B: put.B, A: c.A}
			})
		}
	}
	return recolored(ctx, memo, pic, changes.String(), steps)
}

// colorOfPixel returns c as the colour of a pixel.
func colorOfPixel(c css.Color) imgcolor.NRGBA {
	level := func(v float64) uint8 { return uint8(math.Round(max(0, min(v, 1)) * 255)) } // at most 255: v is held to [0, 1]
	return imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: level(c.A)}
}

// VMLRecolored returns pic, the picture of a shape of a VML drawing of
// PowerPoint, with the colours its p:recolorinfo info lists changed
// (ECMA-376 Part 4, 14.5.2.3 recolorinfo and recolorinfoentry): what is in the
// fromcolor of an entry prints in its tocolor, whatever the others change.
// scheme resolves the name of a colour of the theme. A picture is changed as
// [BlipColors] changes it.
//
// # Corpus evidence
//
//   - govdocs/pptx: PowerPoint prints the equations of 346/346596.pptx, black in
//     their metafiles, in the red, the blue and the accent of their entries.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/O12_templates
//     SalesProposalPresentation_TP10219422.potx changes three colours of one
//     picture.
func VMLRecolored(ctx context.Context, memo *BlipMemo, pic *layout.Picture, info *Element, scheme func(name string) (css.Color, bool)) *layout.Picture {
	if pic == nil || pic.Source == nil && pic.Vector == nil || !VMLOn(info, "recolorstate") {
		return pic
	}
	color := func(s string) (css.Color, bool) {
		if name := vmlSchemeColors[s]; name != "" {
			return scheme(name)
		}
		return VMLColor(s)
	}
	var changes strings.Builder
	put := map[imgcolor.NRGBA]imgcolor.NRGBA{}
	for _, k := range info.Kids() {
		if !k.Is(NSPV, "recolorinfoentry") {
			continue
		}
		from, okF := color(attrOr(k, "fromcolor"))
		to, okT := color(attrOr(k, "tocolor"))
		if !okF || !okT {
			continue
		}
		f, t := colorOfPixel(from), colorOfPixel(to)
		if _, met := put[f]; !met {
			put[f] = t
			fmt.Fprintf(&changes, "v%v%v;", f, t)
		}
	}
	if len(put) == 0 {
		return pic
	}
	return recolored(ctx, memo, pic, changes.String(), []func(imgcolor.NRGBA) imgcolor.NRGBA{func(c imgcolor.NRGBA) imgcolor.NRGBA {
		if t, ok := put[imgcolor.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}]; ok {
			return imgcolor.NRGBA{R: t.R, G: t.G, B: t.B, A: c.A}
		}
		return c
	}})
}

// vmlSchemeColors names, as a DrawingML scheme colour, each of the eight colours
// of the scheme of a presentation before PowerPoint 2007.
var vmlSchemeColors = map[string]string{
	"schemeBackground": "bg1", "schemeText": "tx1", "schemeShadow": "bg2", "schemeTitle": "tx2",
	"schemeFill": "accent1", "schemeAccent": "accent2", "schemeHyperlink": "hlink", "schemeFollowedHyperlink": "folHlink",
}

// recolored returns pic with each of its colours changed by steps, one after
// the other, which changes describes.
func recolored(ctx context.Context, memo *BlipMemo, pic *layout.Picture, changes string, steps []func(imgcolor.NRGBA) imgcolor.NRGBA) *layout.Picture {
	if len(steps) == 0 {
		return pic
	}
	if pic.Source == nil {
		return TonedVector(pic, func(c imgcolor.NRGBA) imgcolor.NRGBA {
			for _, step := range steps {
				c = step(c)
			}
			return c
		})
	}
	key := blipKey{src: pic.Source, changes: changes}
	if enc := memo.get(key); enc != nil {
		return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
	}
	if !memo.takePasses(ctx, pic.Source, len(steps)) {
		return pic
	}
	src, err := pic.Source.Decode(ctx)
	if err != nil {
		memo.Fail(ctx)
		return pic
	}
	b := src.Bounds()
	if err := typeset.ChargeImage(ctx, b.Dx(), b.Dy(), imgcolor.NRGBAModel); err != nil {
		// The refusal stops the conversion, which reports it.
		typeset.ReleaseImage(ctx, src)
		return pic
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	stepped := func(c imgcolor.NRGBA) imgcolor.NRGBA {
		for _, step := range steps {
			c = step(c)
		}
		return c
	}
	// The pixel before and what it became: a picture holds runs of one color.
	var last imgcolor.NRGBA
	put := stepped(last)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if ctx.Err() != nil {
			typeset.ReleaseImage(ctx, src)
			return pic
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			if c := typeset.NRGBAAt(src, x, y); c != last {
				last, put = c, stepped(c)
			}
			out.SetNRGBA(x-b.Min.X, y-b.Min.Y, put)
		}
	}
	enc, err := typeset.EncodeImage(ctx, out)
	typeset.ReleaseImage(ctx, src)
	if err != nil {
		memo.Fail(ctx)
		return pic
	}
	memo.put(key, enc)
	return &layout.Picture{Width: pic.Width, Height: pic.Height, NoRatio: pic.NoRatio, Source: enc}
}

// takePasses counts the pixels of src once for each blipPassChanges of the
// changes that read them, and reports whether [BlipMemo.TakePixels] left
// room for them all.
func (m *BlipMemo) takePasses(ctx context.Context, src *typeset.ImageSource, changes int) bool {
	for i := 0; i < changes; i += blipPassChanges {
		if !m.TakePixels(ctx, src) {
			return false
		}
	}
	return true
}

// blipPassChanges is the colour changes or effects of one blip that cost
// one pass over the picture's pixels. Anti-DoS guard, not
// spec-mandated: ECMA-376 Part 1, 20.1.8.13 blip lists its effects without
// a bound, each reads every pixel of a picture of up to 100 million, and
// Office's dialogs set one recolouring a picture.
const blipPassChanges = 8

// BlipMemo remembers the pictures [BlipColors] recoloured in one
// conversion, by their source and their changes, so that a picture a
// document places many times under the same changes is recoloured once.
// The nil *BlipMemo remembers nothing. A BlipMemo is safe for concurrent
// use and lives as long as the conversion.
type BlipMemo struct {
	mu   sync.Mutex
	done map[blipKey]*typeset.ImageSource
	// cut is set once a recolour is left out past the pixels of the
	// conversion ([BlipMemo.TakePixels]), warned is set once [BlipMemo.Cut]
	// said so.
	cut, warned bool
	// unread is set once a recolor is left out for a picture that does not
	// decode or whose copy does not encode, unreadWarned once
	// [BlipMemo.Unread] said so.
	unread, unreadWarned bool
}

// Fail records that the picture ctx draws keeps its own colors, not having
// been read or written anew; a conversion that ctx or its budget stopped says
// so itself.
func (m *BlipMemo) Fail(ctx context.Context) {
	if m == nil || ctx.Err() != nil || limits.BudgetFrom(ctx).Err() != nil {
		return
	}
	m.mu.Lock()
	m.unread = true
	m.mu.Unlock()
}

// Unread returns the warning that a picture is drawn in its own colors
// because it could not be recolored ([BlipMemo.Fail]), the first time it is
// asked after one was, and "" otherwise.
func (m *BlipMemo) Unread() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unread || m.unreadWarned {
		return ""
	}
	m.unreadWarned = true
	return effect.RecolorsUnread
}

// TakePixels counts the pixels of a recoloured copy of the picture src
// against the pixels the effects of the conversion ctx carries may paint
// ([effect.MaxDocumentPixels]) and reports true, or reports false
// without counting them past it: the caller then draws src in its own
// colours, and [BlipMemo.Cut] says so once. Each recolour decodes the
// picture and writes a new one into the PDF, so a document that places
// one large picture under thousands of different changes would otherwise
// take minutes and gigabytes.
func (m *BlipMemo) TakePixels(ctx context.Context, src *typeset.ImageSource) bool {
	if limits.BudgetFrom(ctx).TakeEffectPixels(int64(src.Width)*int64(src.Height), effect.MaxDocumentPixels) {
		return true
	}
	if m != nil {
		m.mu.Lock()
		m.cut = true
		m.mu.Unlock()
	}
	return false
}

// Cut returns the warning that recoloured pictures were drawn in their
// own colours past the pixels of the conversion ([BlipMemo.TakePixels]),
// the first time it is asked after one was, and "" otherwise.
func (m *BlipMemo) Cut() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cut || m.warned {
		return ""
	}
	m.warned = true
	return effect.RecolorsCut()
}

// blipKey names a recoloured picture: its source and its changes, written
// out.
type blipKey struct {
	src     *typeset.ImageSource
	changes string
}

// Changed returns the source m keeps for the picture src under the
// changes a caller names by changes, nil when m keeps none. A converter
// that changes pictures by rules of its own remembers them in the same
// memo, its changes named apart from [BlipColors]' ([BlipMemo.Keep]).
func (m *BlipMemo) Changed(src *typeset.ImageSource, changes string) *typeset.ImageSource {
	return m.get(blipKey{src: src, changes: changes})
}

// Keep remembers enc as the picture src under the changes named by changes
// ([BlipMemo.Changed]).
func (m *BlipMemo) Keep(src *typeset.ImageSource, changes string, enc *typeset.ImageSource) {
	m.put(blipKey{src: src, changes: changes}, enc)
}

// get returns the recoloured source of key, nil when m has none.
func (m *BlipMemo) get(key blipKey) *typeset.ImageSource {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done[key]
}

// put remembers enc as the recoloured source of key.
func (m *BlipMemo) put(key blipKey, enc *typeset.ImageSource) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done == nil {
		m.done = map[blipKey]*typeset.ImageSource{}
	}
	m.done[key] = enc
}

// tinted returns c with its hue moved the share of the way toward the hue
// to, in turns, the short way round, its saturation, lightness and alpha
// kept ([BlipColors]). A grey has no hue and stays.
func tinted(c imgcolor.NRGBA, to, share float64) imgcolor.NRGBA {
	h, s, l := toHSL(css.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, A: 1})
	if s == 0 {
		return c
	}
	d := to - h
	switch {
	case d > 0.5:
		d--
	case d < -0.5:
		d++
	}
	h = math.Mod(h+float64(d*share)+1, 1)
	o := fromHSL(h, s, l, 1)
	level := func(v float64) uint8 { return uint8(math.Round(max(0, min(v, 1)) * 255)) } // at most 255: v is held to [0, 1]
	return imgcolor.NRGBA{R: level(o.R), G: level(o.G), B: level(o.B), A: c.A}
}
