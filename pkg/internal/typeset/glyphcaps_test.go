package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// largeBitmapFace returns a face whose A is a red square of side pixels at
// 10 pixels per em, and whose image is of side by side pixels.
func largeBitmapFace(t *testing.T, side int) *typeset.Face {
	t.Helper()
	cblc, cbdt := fontbuild.ColorBitmaps(10, map[uint16]fontbuild.BitmapGlyph{
		1: {PNG: solidPNG(t, side, side, color.NRGBA{R: 255, A: 255}), Width: 10, Height: 10, Top: 10, Advance: 10},
	})
	prog := fontbuild.TrueType{PostScriptName: "LargeBitmap", Family: "LargeBitmap", Subfamily: "Regular", NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{{Name: "A", Unicode: 'A', Advance: 1000, Empty: true}},
		Extra:  map[string][]byte{"CBLC": cblc, "CBDT": cbdt}}.Build()
	return &typeset.Face{Program: prog, Key: "large"}
}

// TestColourGlyphs_FollowMaxImagePixels checks the image of a colour glyph is
// held to the caller's MaxImagePixels alone: a large one is painted, and one
// past the limit ends the conversion with the field to raise, never a blank
// glyph.
func TestColourGlyphs_FollowMaxImagePixels(t *testing.T) {
	t.Parallel()
	const side = 2100
	face := largeBitmapFace(t, side)
	doc := &typeset.Document{Pages: []*typeset.Page{letter(run(t, face, 72, typeset.Point{X: 72, Y: 144}, "A"))}}
	img := render(t, open(t, write(t, doc)), 1)
	if !near(img, 72+36, 144-36, color.NRGBA{R: 255, A: 255}, 8) {
		t.Errorf("the glyph at (108, 108) = %v, want red", img.At(108, 108))
	}

	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: side*side - 1})
	defer done()
	err := typeset.Write(ctx, doc, io.Discard, typeset.Options{})
	if !limits.Stops(err) || !errors.Is(err, limits.ErrImageTooLarge) || limits.Field(err) != "MaxImagePixels" {
		t.Errorf("past the limit: %v, naming %q", err, limits.Field(err))
	}
}

// TestWrite_NamesTheWholeTextOfAGlyph checks a glyph that stands for more
// characters than a ToUnicode entry holds, 256 UTF-16 units (ISO 32000-1, 9.10.3), is
// written with all of them in an ActualText span (14.9.4), in a font of
// outlines and in one of bitmaps.
func TestWrite_NamesTheWholeTextOfAGlyph(t *testing.T) {
	t.Parallel()
	bitmaps, _ := colourFaces(t)
	for _, face := range []*typeset.Face{sans, bitmaps} {
		f, err := embed.Load(t.Context(), face.Program)
		if err != nil {
			t.Fatal(err)
		}
		gid, ok := f.GID('A')
		if !ok {
			t.Fatal("the face lacks A")
		}
		want := strings.Repeat("abcdefgh", 100)
		txt := &typeset.Text{Face: face, Size: 12, Color: typeset.Black, Origin: typeset.Point{X: 72, Y: 144}}
		txt.AddGlyph(gid, 0, 0, want)
		out := write(t, &typeset.Document{Pages: []*typeset.Page{letter(txt)}})
		content := append(inflated(t, out), out...) // the CMap of an outline font is not compressed
		units := strings.Repeat("00610062006300640065006600670068", 100)
		if !bytes.Contains(content, []byte("/ActualText <FEFF"+units+">")) {
			t.Errorf("%s: no span names the %d characters of the glyph", face.Key, len(want))
		}
		if entry := []byte("> <" + units[:4*256] + ">\n"); !bytes.Contains(content, entry) {
			t.Errorf("%s: the glyph's code does not map to the first 256 of them", face.Key)
		}
	}
}
