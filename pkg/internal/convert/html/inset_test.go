package html

import (
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// insetPage is a page of 300 by 400 points with margins of 50.
func insetPage() Options {
	return Options{PageWidth: 300, PageHeight: 400, MarginTop: 50, MarginRight: 50, MarginBottom: 50, MarginLeft: 50}
}

func convertInset(t *testing.T, src string, o Options, in Inset) (*typeset.Document, Area) {
	t.Helper()
	out, area, err := ConvertInset(t.Context(), strings.NewReader(src), testFonts(t), o, in)
	if err != nil {
		t.Fatal(err)
	}
	return out, area
}

// TestConvertInset_Area leaves room at the top of the first page alone, and
// measures the area.
func TestConvertInset_Area(t *testing.T) {
	const box = `<body style="margin: 0"><div style="height: 100pt"></div>`
	tall := Band{HTML: `<div style="height: 80pt"></div>`, Room: RoomContent}
	for name, tc := range map[string]struct {
		o     func(*Options)
		top   float64
		bare  bool
		want  Area
		sheet float64 // The height of the page.
	}{
		"a page":                         {func(*Options) {}, 0, false, Area{Height: 300}, 400},
		"room at the top":                {func(*Options) {}, 120, false, Area{Height: 180}, 400},
		"a header that grows":            {func(o *Options) { o.Bands = []Band{tall} }, 120, false, Area{Height: 150, Grown: 30}, 400},
		"a header, bare":                 {func(o *Options) { o.Bands = []Band{tall} }, 0, true, Area{Height: 300}, 400},
		"a single page":                  {func(o *Options) { o.SinglePage = true }, 0, false, Area{Height: 100}, 200},
		"a single page, room at its top": {func(o *Options) { o.SinglePage = true }, 120, false, Area{Height: 100}, 320},
		"half the scale":                 {func(o *Options) { o.SinglePage, o.Scale = true, 0.5 }, 120, false, Area{Height: 50}, 270},
	} {
		o := insetPage()
		tc.o(&o)
		out, area := convertInset(t, box, o, Inset{Top: tc.top, Bare: tc.bare})
		if math.Abs(area.Height-tc.want.Height) > 0.8 || math.Abs(area.Grown-tc.want.Grown) > 0.8 {
			t.Errorf("%s: area %+v, want %+v", name, area, tc.want)
		}
		if h := out.Pages[0].Height; len(out.Pages) != 1 || math.Abs(h-tc.sheet) > 0.8 {
			t.Errorf("%s: %d pages, the first %v points high, want %v", name, len(out.Pages), h, tc.sheet)
		}
	}
	for name, top := range map[string]float64{"negative": -1, "no number": math.NaN()} {
		if _, _, err := ConvertInset(t.Context(), strings.NewReader("x"), testFonts(t), insetPage(), Inset{Top: top}); !errors.Is(err, typeset.ErrInvalidOptions) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestConvertInset_BandsAreTheCallers gives a band nothing of the document:
// neither its rules, nor its attributes, nor its files.
func TestConvertInset_BandsAreTheCallers(t *testing.T) {
	const src = `<html class="dark" style="font-size: 40px"><style>p { font-size: 60px } .dark p { display: none !important } @page { @top-left { content: "FAKE" } }</style><b>body</b>`
	o := insetPage()
	o.Resources = fstest.MapFS{"a.png": {Data: redPNG(t, 4, 4)}}
	o.UserStylesheets = []string{"p { font-size: 20px }"}
	o.Bands = []Band{{HTML: `<p>band</p><img src="a.png" alt="">`, Footer: true}}
	out, _ := convertInset(t, src, o, Inset{Style: "p { color: red } b { font-size: 10px }"})
	var body, band *typeset.Text
	for _, tx := range texts(out) {
		switch s := runText(tx); s {
		case "body":
			body = tx
		case "band":
			band = tx
		default:
			t.Errorf("text %q", s)
		}
	}
	if body == nil || band == nil {
		t.Fatalf("texts %+v", texts(out))
	}
	if body.Size != 7.5 || band.Size != 15 {
		t.Errorf("the body is %v points and the band %v, want 7.5 and 15", body.Size, band.Size)
	}
	if n := countImages(out); n != 0 {
		t.Errorf("the band draws %d pictures of the document", n)
	}
}
