package rtf_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/docx"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// testFonts returns an index of two faces of the ASCII characters: Test Sans,
// half an em a character and a quarter a space, and Test Mono, 0.6 em each, which holds a non-breaking
// hyphen too.
func testFonts(t testing.TB) *text.Fonts {
	t.Helper()
	dir := t.TempDir()
	for name, advances := range map[string][2]uint16{"Sans": {500, 250}, "Mono": {600, 600}} {
		glyphs := []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: advances[1], Empty: true}}
		for r := rune('!'); r <= '~'; r++ {
			glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: advances[0]})
		}
		if name == "Mono" {
			glyphs = append(glyphs, fontbuild.Glyph{Name: "uni2011", Unicode: 0x2011, Advance: advances[0]})
		}
		face := fontbuild.TrueType{PostScriptName: "Test" + name + "-Regular", Family: "Test " + name, Subfamily: "Regular", NotdefAdvance: advances[0], Glyphs: glyphs}.Build()
		if err := os.WriteFile(filepath.Join(dir, name+".ttf"), face, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// picture returns a PNG picture of w by h pixels as RTF writes its bytes.
func picture(t testing.TB, w, h int) string {
	t.Helper()
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(pic.Bytes())
}

// everything is a source that uses most of what the reader reads.
func everything(t testing.TB) string {
	t.Helper()
	return `{\rtf1\ansi\ftnbj{\fonttbl{\f0 Test Sans;}}{\colortbl;\red255\green0\blue0;}{\stylesheet{\s1\b heading 1;}}{\header h\par}` +
		`\pard\s1\b title\par\pard a{\cf1 b}{\super\chftn}{\footnote{\super\chftn} n}\par` +
		`\trowd\cellx2000\cellx4000\intbl c\cell d\cell\row\pard` +
		`{\field{\*\fldinst HYPERLINK "http://a.example"}{\fldrslt e}}\par{\pict\pngblip\picwgoal400\pichgoal200 ` + picture(t, 8, 4) + `}\par` +
		`{\shp{\*\shpinst\shpleft0\shptop0\shpright900\shpbottom900{\sp{\sn shapeType}{\sv 202}}{\shptxt f\par}}}\page g\sect\sectd\cols2 h\par}`
}

func TestConvert(t *testing.T) {
	doc, err := docx.ConvertRTF(context.Background(), strings.NewReader(everything(t)), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Pages) != 3 {
		t.Errorf("%d pages, want 3", len(doc.Pages))
	}
	for _, w := range doc.Warnings {
		t.Errorf("warning %v: %s", w.Code, w.Message)
	}
}

func TestConvert_OtherSource(t *testing.T) {
	for _, src := range []string{"", "text", `{\pwd`, "PK\x03\x04"} {
		if _, err := docx.ConvertRTF(context.Background(), strings.NewReader(src), testFonts(t), office.Options{}); !errors.Is(err, office.ErrMalformed) {
			t.Errorf("%q: %v", src, err)
		}
	}
}

func TestConvert_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := docx.ConvertRTF(ctx, strings.NewReader(everything(t)), testFonts(t), office.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

func FuzzConvert(f *testing.F) {
	f.Add([]byte(everything(f)))
	f.Add([]byte(`{\rtf1\trowd\clmgf\cellx100\clvmgf\cellx90\intbl\itap2 a\nestcell{\*\nesttableprops\trowd\cellx50\nestrow}\cell\cell\row{\do\dpgroup\dpline\dpptx1\dppty2\dpendgroup}`))
	f.Add([]byte(`{\rtf1{\*\listtable{\list{\listlevel\levelnfc0{\leveltext\'02\'00.;}{\levelnumbers\'01;}}\listid1}}{\*\listoverridetable{\listoverride\listid1\ls1}}\ls1 a\par{\*\pn\pnlvlbody\pndec{\pntxta .}}b\par{\mmath{\*\moMath{\mf{\mnum{\mr a}}{\mden{\mr b}}}}}}`))
	f.Add([]byte(`{\rtf1{\*\revtbl{A;}}{\deleted a}{\revised b}{\*\atnid x}\chatn{\*\annotation c}{\field{\*\fldinst{\*\formfield\fftype2{\*\ffl x}}FORMDROPDOWN}{\fldrslt}}{\pict\wmetafile8\picw1\pich1\bin4 abcd}{\upr{a}{\*\ud{\u8364 ?}}}}`))
	fonts := testFonts(f)
	f.Fuzz(func(t *testing.T, src []byte) {
		doc, err := docx.ConvertRTF(context.Background(), bytes.NewReader(src), fonts, office.Options{MaxPages: 50})
		if err == nil && len(doc.Pages) == 0 {
			t.Fatal("no page without an error")
		}
	})
}

// TestConvert_HeaderLinks links the address a header links on every page.
func TestConvert_HeaderLinks(t *testing.T) {
	src := `{\rtf1\ansi{\fonttbl{\f0 Test Sans;}}{\header{\field{\*\fldinst HYPERLINK "http://a.example"}{\fldrslt site}}\par}a\page b\par}`
	doc, err := docx.ConvertRTF(context.Background(), strings.NewReader(src), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(doc.Pages))
	}
	for i, pg := range doc.Pages {
		if len(pg.Links) != 1 || !strings.HasPrefix(pg.Links[0].URI, "http://a.example") {
			t.Errorf("page %d: links %+v, want the header's", i+1, pg.Links)
		}
	}
}

// TestConvert_BitmapWithoutPixels warns of a bitmap that ends in its
// header, as of any other picture that does not decode.
func TestConvert_BitmapWithoutPixels(t *testing.T) {
	d, err := docx.ConvertRTF(t.Context(), strings.NewReader(`{\rtf1 a{\pict\dibitmap0\picw10\pich10\picwgoal150\pichgoal150 28000000}b}`), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0].Message, "picture") {
		t.Errorf("warnings %+v, want one of the picture left out", d.Warnings)
	}
}

// TestConvert_DateWords prints the date words as the specification shows them
// (RTF 1.9.1, Special Characters): short, long and abbreviated.
func TestConvert_DateWords(t *testing.T) {
	opts := office.Options{PrintDate: time.Date(2015, 7, 22, 13, 5, 0, 0, time.UTC)}
	doc, err := docx.ConvertRTF(t.Context(), strings.NewReader(`{\rtf1{\fonttbl{\f0 Test Sans;}}\chdate\par\chdpl\par\chdpa\par}`), testFonts(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	last := math.Inf(-1)
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Origin.Y > last {
					got, last = append(got, ""), v.Origin.Y
				}
				for i := range v.Glyphs {
					got[len(got)-1] += v.GlyphText(i)
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(doc.Pages[0].Content)
	if want := []string{"7/22/2015", "Wednesday, July 22, 2015", "Wed, Jul 22, 2015"}; !slices.Equal(got, want) {
		t.Errorf("the date words print %q, want %q", got, want)
	}
}
