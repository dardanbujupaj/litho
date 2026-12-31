package ooxml

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestBlipColors checks a blip's colour change, colour replacement and
// tint: the red pixel of a clrChange's clrFrom takes its transparent
// clrTo, the others keep their colour; a clrRepl paints every pixel in
// its colour, each keeping its alpha; a tint moves each hue toward its
// own; and a blip asking for none returns the picture itself.
func TestBlipColors(t *testing.T) {
	ctx := context.Background()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 0xDC, G: 0x28, B: 0x28, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{G: 255, A: 255})
	img.SetNRGBA(2, 0, color.NRGBA{B: 255, A: 128})
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 3, Height: 1, Source: src}
	held := func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) }
	blipOf := func(body string) *Element {
		root, err := Parse(ctx, []byte(`<a:blip xmlns:a="`+NSA+`">`+body+`</a:blip>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !root.Is(NSA, "blip") {
			root = root.Child(NSA, "blip")
		}
		return root
	}
	pixels := func(p *layout.Picture) []color.NRGBA {
		got, err := p.Source.Decode(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []color.NRGBA
		for x := range 3 {
			out = append(out, color.NRGBAModel.Convert(got.At(x, 0)).(color.NRGBA))
		}
		return out
	}
	change := BlipColors(ctx, nil, pic, blipOf(`<a:clrChange><a:clrFrom><a:srgbClr val="DC2828"/></a:clrFrom><a:clrTo><a:srgbClr val="DC2828"><a:alpha val="0"/></a:srgbClr></a:clrTo></a:clrChange>`), held)
	if got := pixels(change); got[0].A != 0 || got[1] != (color.NRGBA{G: 255, A: 255}) || got[2].A != 128 {
		t.Errorf("colour change %v, want the red pixel transparent, the others kept", got)
	}
	repl := BlipColors(ctx, nil, pic, blipOf(`<a:clrRepl><a:srgbClr val="C00000"/></a:clrRepl>`), held)
	want := []color.NRGBA{{R: 0xC0, A: 255}, {R: 0xC0, A: 255}, {R: 0xC0, A: 128}}
	if got := pixels(repl); got[0] != want[0] || got[1] != want[1] || got[2].R != 0xC0 || got[2].A != 128 {
		t.Errorf("colour replacement %v, want %v", got, want)
	}
	// A tint of 60% toward yellow moves green (120 degrees) to 84 degrees
	// and blue (240) to 132, the short way, keeping their saturation and
	// lightness.
	tint := BlipColors(ctx, nil, pic, blipOf(`<a:tint hue="3600000" amt="60000"/>`), held)
	if got := pixels(tint); got[1] != (color.NRGBA{R: 0x99, G: 0xFF, A: 255}) || got[2] != (color.NRGBA{R: 0x00, G: 0xFF, B: 0x33, A: 128}) {
		t.Errorf("tint %v, want 99FF00 and 00FF33 at half alpha", got)
	}
	if got := BlipColors(ctx, nil, pic, blipOf(`<a:grayscl/>`), held); got != pic {
		t.Errorf("a blip without colour changes gave %p, want the picture itself", got)
	}
	// The changes past blipPassChanges paint too, in another pass.
	nine := strings.Repeat(`<a:clrRepl><a:srgbClr val="C00000"/></a:clrRepl>`, blipPassChanges) + `<a:clrRepl><a:srgbClr val="0000FF"/></a:clrRepl>`
	if got := pixels(BlipColors(ctx, nil, pic, blipOf(nine), held)); got[0] != (color.NRGBA{B: 0xFF, A: 255}) {
		t.Errorf("nine replacements %v, want the ninth's blue", got[0])
	}
	// A picture placed again under the same changes takes the picture the
	// memo holds, recoloured once.
	var memo BlipMemo
	first := BlipColors(ctx, &memo, pic, blipOf(`<a:tint hue="3600000" amt="60000"/>`), held)
	again := BlipColors(ctx, &memo, pic, blipOf(`<a:tint hue="3600000" amt="60000"/>`), held)
	other := BlipColors(ctx, &memo, pic, blipOf(`<a:tint hue="7200000" amt="60000"/>`), held)
	if again.Source != first.Source || other.Source == first.Source {
		t.Errorf("sources %p, %p and %p: want the same changes to share one, other changes their own", first.Source, again.Source, other.Source)
	}
}

// TestBlipRecolours_ShareAndCut checks that the tones of a blip, like
// its colour changes, are applied once to a picture placed again under
// the same ones, and that past the pixels the conversion's effects may
// paint, a picture is drawn in its own colours by each recolouring stage
// with one warning.
func TestBlipRecolours_ShareAndCut(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	src, err := typeset.EncodeImage(ctx, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 10, Height: 10, Source: src}
	held := func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) }
	blipOf := func(body string) *Element {
		root, err := Parse(ctx, []byte(`<a:blip xmlns:a="`+NSA+`">`+body+`</a:blip>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	var memo BlipMemo
	grey := BlipTones(ctx, &memo, pic, blipOf(`<a:grayscl/>`), held, false)
	if again := BlipTones(ctx, &memo, pic, blipOf(`<a:grayscl/>`), held, false); grey == pic || again.Source != grey.Source {
		t.Errorf("sources %p and %p: want the same tones to share one", grey.Source, again.Source)
	}
	if msg := memo.Cut(); msg != "" {
		t.Errorf("a warning %q before any cut", msg)
	}
	// Leave 99 pixels of the conversion's effects: a picture of 100 is
	// no longer recoloured.
	if !mem.TakeEffectPixels(effect.MaxDocumentPixels-100-99, effect.MaxDocumentPixels) {
		t.Fatal("taking the effect pixels")
	}
	if got := BlipColors(ctx, &memo, pic, blipOf(`<a:clrRepl><a:srgbClr val="C00000"/></a:clrRepl>`), held); got != pic {
		t.Error("a colour change past the pixels was applied")
	}
	if got := BlipTones(ctx, &memo, pic, blipOf(`<a:biLevel thresh="50000"/>`), held, false); got != pic {
		t.Error("a tone past the pixels was applied")
	}
	if msg := memo.Cut(); !strings.Contains(msg, "own colours") {
		t.Errorf("warning %q, want one saying the pictures keep their colours", msg)
	}
	if msg := memo.Cut(); msg != "" {
		t.Errorf("a second warning %q", msg)
	}
	if again := BlipTones(ctx, &memo, pic, blipOf(`<a:grayscl/>`), held, false); again.Source != grey.Source {
		t.Error("a recolour already made was not shared past the pixels")
	}
}

// TestBlipColors_Vector changes and tones the flat colours of a vector
// picture as pixels of those colours (ECMA-376 Part 1, 20.1.8.16, 20.1.8.42
// and 20.1.8.23), its other fragments kept.
func TestBlipColors_Vector(t *testing.T) {
	t.Parallel()
	white, green := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{G: 1, A: 1}
	pic := &layout.Picture{Width: 10, Height: 5, Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Fill: &typeset.Fill{Color: white}, Stroke: &typeset.Stroke{Color: green}}}
	}}
	theme := func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) }
	for _, tc := range []struct {
		blip         string
		fill, stroke typeset.Color // the zero colour for none
	}{
		{`<a:clrChange><a:clrFrom><a:srgbClr val="FFFFFF"/></a:clrFrom><a:clrTo><a:srgbClr val="FFFFFF"><a:alpha val="0"/></a:srgbClr></a:clrTo></a:clrChange>`, typeset.Color{}, green},
		{`<a:duotone><a:srgbClr val="000000"/><a:srgbClr val="FF0000"/></a:duotone>`, typeset.Color{R: 1, A: 1}, typeset.Color{R: 182.0 / 255, A: 1}},
		{`<a:lum bright="100000"/>`, white, white},
	} {
		blip, err := Parse(t.Context(), []byte(`<a:blip xmlns:a="`+NSA+`">`+tc.blip+`</a:blip>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := BlipTones(t.Context(), nil, BlipColors(t.Context(), nil, pic, blip, theme), blip, theme, true)
		if got.Width != 10 || got.Height != 5 || got.Vector == nil {
			t.Fatalf("picture %+v", got)
		}
		p := got.Vector(t.Context(), typeset.Rect{Width: 1, Height: 1})[0].(*typeset.Path)
		var fill typeset.Color
		if p.Fill != nil {
			fill = p.Fill.Color
		}
		if fill != tc.fill || p.Stroke.Color != tc.stroke {
			t.Errorf("%s: fill %v stroke %v, want %v and %v", tc.blip, fill, p.Stroke.Color, tc.fill, tc.stroke)
		}
	}
	if p := pic.Vector(t.Context(), typeset.Rect{})[0].(*typeset.Path); p.Fill.Color != white {
		t.Error("the picture given was changed")
	}
}

// TestVMLRecolored changes each colour a p:recolorinfo lists once, whatever the
// others give, by its value or by its name in the theme.
func TestVMLRecolored(t *testing.T) {
	t.Parallel()
	white, green := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{G: 1, A: 1}
	pic := &layout.Picture{Width: 10, Height: 5, Vector: func(context.Context, typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Fill: &typeset.Fill{Color: white}, Stroke: &typeset.Stroke{Color: green}}}
	}}
	scheme := func(name string) (css.Color, bool) { return css.Color{B: 1, A: 1}, name == "accent2" }
	for _, tc := range []struct {
		state, entries string
		fill, stroke   typeset.Color
	}{
		{"t", `<p:recolorinfoentry fromcolor="rgb(255,255,255)" tocolor="rgb(0,255,0)"/><p:recolorinfoentry fromcolor="rgb(0,255,0)" tocolor="schemeAccent"/>`, green, typeset.Color{B: 1, A: 1}},
		{"t", `<p:recolorinfoentry fromcolor="rgb(0,255,0)" tocolor="red"/><p:recolorinfoentry fromcolor="rgb(0,255,0)" tocolor="rgb(0,0,0)"/>`, white, typeset.Color{R: 1, A: 1}},
		{"t", `<p:recolorinfoentry fromcolor="rgb(0,255,0)" tocolor="schemeText"/><p:recolorinfoentry tocolor="red"/>`, white, green},
		{"f", `<p:recolorinfoentry fromcolor="rgb(0,255,0)" tocolor="red"/>`, white, green},
	} {
		info, err := Parse(t.Context(), []byte(`<p:recolorinfo xmlns:p="`+NSPV+`" recolorstate="`+tc.state+`">`+tc.entries+`</p:recolorinfo>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := VMLRecolored(t.Context(), nil, pic, info, scheme)
		p := got.Vector(t.Context(), typeset.Rect{Width: 1, Height: 1})[0].(*typeset.Path)
		if p.Fill.Color != tc.fill || p.Stroke.Color != tc.stroke {
			t.Errorf("%s %s: fill %v stroke %v, want %v and %v", tc.state, tc.entries, p.Fill.Color, p.Stroke.Color, tc.fill, tc.stroke)
		}
	}
	if VMLRecolored(t.Context(), nil, pic, nil, scheme) != pic {
		t.Error("a picture without a p:recolorinfo is not the one given")
	}
}

// TestBlipColors_WebP recolours and crops a WebP picture as any other raster
// one.
func TestBlipColors_WebP(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	pic, _, err := DecodePicture(t.Context(), imagetest.RIFFWebP(imagetest.Chunk{FourCC: "VP8L", Body: imagetest.VP8L(img)}), nil, "p")
	if err != nil {
		t.Fatal(err)
	}
	blip, err := Parse(t.Context(), []byte(`<a:blip xmlns:a="`+NSA+`"><a:clrChange><a:clrFrom><a:srgbClr val="FFFFFF"/></a:clrFrom><a:clrTo><a:srgbClr val="C00000"/></a:clrTo></a:clrChange></a:blip>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	red := BlipColors(t.Context(), nil, pic, blip, func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) })
	got, err := red.Source.Decode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c := color.NRGBAModel.Convert(got.At(3, 1)); c != (color.NRGBA{R: 0xC0, A: 0xFF}) {
		t.Errorf("the white of the picture turns %v, want C00000", c)
	}
	if c := Cropped(red, [4]float64{0, 0.5, 0, 0}); c.Vector == nil || c.Width != pic.Width/2 {
		t.Errorf("cropped to %v by %v", c.Width, c.Height)
	}
}
