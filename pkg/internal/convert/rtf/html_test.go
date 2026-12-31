package rtf

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// onePixel is a PNG of one pixel.
const onePixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

var classRule = regexp.MustCompile(`\.(c\d+)\{([^}]*)\}`)

// body returns the body of the HTML of the rich text src, each class written
// as the declarations of its rule.
func body(t *testing.T, src string) string {
	t.Helper()
	page, _, _, err := HTML(t.Context(), office.NewSource([]byte(src)))
	if err != nil {
		t.Fatal(err)
	}
	_, b, _ := strings.Cut(page, "<body>")
	b, _, _ = strings.Cut(b, "</body>")
	for _, m := range classRule.FindAllStringSubmatch(page, -1) {
		b = strings.ReplaceAll(b, `class="`+m[1]+`"`, "{"+m[2]+"}")
	}
	return b
}

func TestHTML(t *testing.T) {
	png, err := base64.StdEncoding.DecodeString(onePixel)
	if err != nil {
		t.Fatal(err)
	}
	picture := `{\pict\pngblip\picwgoal200\pichgoal400 ` + hex.EncodeToString(png) + `}`
	const cell = `\trowd\cellx1000\cellx2000 `
	for _, tc := range []struct {
		name, in string
		want     []string
		not      []string
	}{
		{"runs", `{\rtf1{\colortbl;\red255\green0\blue0;}\b\i\ul\cf1\fs20 a\plain  <&}`, []string{"font-weight:bold;font-style:italic;", "text-decoration:underline;", "color:#FF0000;", "font-size:10pt;", ">a</span>", "&lt;&amp;"}, []string{"<&"}},
		{"raised", `{\rtf1 x{\super 2}{\sub 3}}`, []string{"<sup>2</sup>", "<sub>3</sub>"}, nil},
		{"paragraph", `{\rtf1\pard\qc\li200\fi-100\sb40\sa60 a\par}`, []string{"<p {margin-inline-start:10pt;text-indent:-5pt;text-align:center;margin-top:2pt;margin-bottom:3pt;}>"}, nil},
		{"a style's formatting", `{\rtf1{\stylesheet{\s1\qc\b head;}}\pard\plain\s1\qc\b a\par}`, []string{"text-align:center;", "font-weight:bold;"}, nil},
		{"heading", `{\rtf1\pard\outlinelevel1 a\par\pard\outlinelevel1\par}`, []string{"<h2", "</h2><p"}, nil},
		{"empty paragraph", `{\rtf1 a\par\par b}`, []string{"<br></span></p>"}, nil},
		{"label of a list", `{\rtf1\pard{\listtext\f0 1.\tab}\ls1 a\par}`, []string{"1.\ta"}, nil},
		{"label of an older list", `{\rtf1\pard{\pntext\f0 2.\tab}{\*\pn\pnlvlbody\pndec}b\par}`, []string{"2.\tb"}, nil},
		{"bullet of a symbol font", `{\rtf1{\fonttbl{\f1\fcharset2 Symbol;}}{\f1\'b7}}`, []string{`{font-family:"Symbol";}`, "\uf0b7"}, nil},
		{"link", `{\rtf1{\field{\*\fldinst HYPERLINK "http://a.example/?a=1&b=2"}{\fldrslt b}}c}`, []string{`<a href="http://a.example/?a=1&amp;b=2"`, ">b</a>c"}, []string{"HYPERLINK"}},
		{"link over paragraphs", `{\rtf1{\field{\*\fldinst HYPERLINK "http://a.example"}{\fldrslt b\par c}}\par d}`, []string{">b</a></p>", ">c</a></p><p>d"}, nil},
		{"fields in a link", `{\rtf1{\field{\*\fldinst HYPERLINK "http://a.example"}{\fldrslt a{\field{\*\fldinst PAGE}{\fldrslt 1}}b{\field{\*\fldinst HYPERLINK "http://b.example"}{\fldrslt c}}d}}e}`, []string{`<a href="http://a.example" style="color:inherit;text-decoration:none">a1b</a><a href="http://b.example" style="color:inherit;text-decoration:none">c</a><a href="http://a.example" style="color:inherit;text-decoration:none">d</a>e`}, nil},
		{"hidden text", `{\rtf1 a{\v b}c}`, []string{"<p>ac</p>"}, nil},
		{"deleted text", `{\rtf1 a{\deleted b}c}`, []string{"<p>ac</p>"}, nil},
		{"page break", `{\rtf1 a\page b}`, []string{"</p><p {break-before:page;}>"}, nil},
		{"table", `{\rtf1` + cell + `\pard\intbl a\cell b\cell\row}`, []string{"<table {width:100pt;", "<col {width:50pt}>", "<td"}, []string{"span="}},
		{"joined cells", `{\rtf1\trowd\clvmgf\cellx1000\cellx2000\pard\intbl a\cell b\cell\row\trowd\clvmrg\cellx1000\cellx2000 \cell c\cell\row\trowd\cellx2000 d\cell\row}`, []string{` rowspan="2"`, ` colspan="2"`}, nil},
		{"box", `{\rtf1\pard\brdrb\brdrs\brdrw20 a\par b\par\pard c\par}`, []string{"<div {border-bottom:1pt solid #000;padding-bottom:0pt;}><p", "</p></div><p"}, nil},
		{"note", `{\rtf1\ftnbj a{\footnote\ftnalt x}{\footnote y}}`, []string{"a<sup>(1)</sup><sup>1</sup>", "<p><sup>1</sup> y</p><p><sup>(1)</sup> x</p>"}, nil},
		{"picture", `{\rtf1 a` + picture + `}`, []string{`<img src="word/media/`, "{width:10.00pt;height:20.00pt;}"}, nil},
		{"picture in a note", `{\rtf1\ftnbj a{\footnote b` + picture + `}}`, []string{`<img src="word/media/`}, nil},
		{"note in a note", `{\rtf1\ftnbj a{\footnote b{\footnote c}}}`, []string{"> b", "> c"}, nil},
		{"note in a header", `{\rtf1\ftnbj{\header{\footnote b}}a}`, nil, []string{"b</p>"}},
		{"text box", `{\rtf1 a{\shp{\*\shpinst\shpleft0\shptop0\shpright2000\shpbottom1000{\sp{\sn shapeType}{\sv 202}}{\shptxt b\par}}}c\par d}`, []string{"<p>ac</p><div><p>b</p></div><p>d</p>"}, nil},
	} {
		got := body(t, tc.in)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %s\nlacks %s", tc.name, got, w)
			}
		}
		for _, w := range tc.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: %s\nhas %s", tc.name, got, w)
			}
		}
	}
}

func TestHTML_Font(t *testing.T) {
	page, _, _, err := HTML(t.Context(), office.NewSource([]byte(`{\rtf1\deff1{\fonttbl{\f1 A</style>\"\{\}x;}}{\info{\title <b>}}a}`)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(page, "</style>") != 1 || !strings.Contains(page, `body{font-family:"A/style{}x";`) || !strings.Contains(page, "<title>&lt;b&gt;</title>") {
		t.Errorf("names of the source end the style sheet or the title: %s", page)
	}
}

func TestHTML_Pictures(t *testing.T) {
	png, err := base64.StdEncoding.DecodeString(onePixel)
	if err != nil {
		t.Fatal(err)
	}
	page, files, _, err := HTML(t.Context(), office.NewSource([]byte(`{\rtf1{\pict\pngblip `+hex.EncodeToString(png)+`}}`)))
	if err != nil {
		t.Fatal(err)
	}
	_, name, _ := strings.Cut(page, `<img src="`)
	name, _, _ = strings.Cut(name, `"`)
	if got, err := fs.ReadFile(files, name); err != nil || string(got) != string(png) {
		t.Errorf("%s reads %d bytes, %v; want the picture's", name, len(got), err)
	}
	if _, err := fs.ReadFile(files, "nosuch"); err == nil {
		t.Error("a file the source does not hold opens")
	}
}

func TestHTML_DrawingLeftOut(t *testing.T) {
	_, _, warnings, err := HTML(t.Context(), office.NewSource([]byte(`{\rtf1{\shp{\*\shpinst\shpleft0\shptop0\shpright2000\shpbottom1000{\sp{\sn shapeType}{\sv 1}}}}}`)))
	if err != nil || len(warnings) != 1 || warnings[0].Code != warn.ContentUnsupported || warnings[0].Effect != warn.Omitted {
		t.Errorf("warnings %+v, %v; want one", warnings, err)
	}
}

// TestHTML_KeepsThePage checks that the elements of the reader leave the
// budget with the reading, which the HTML document is charged after, and that
// the page stays.
func TestHTML_KeepsThePage(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	src := office.NewSource([]byte(`{\rtf1 ` + strings.Repeat(`a{\b b}\par `, 1000) + `}`))
	page, _, _, err := HTML(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if n := mem.Passing(); n < int64(len(page)) || n > int64(len(page))+64 {
		t.Errorf("%d bytes held after the reading, for a page of %d", n, len(page))
	}
}

// TestHTML_Budget checks that the page is charged as it grows: a link of a
// long address over many paragraphs, and fonts of long names, are written
// again for each.
func TestHTML_Budget(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	var runs strings.Builder
	for i := range 100 {
		runs.WriteString(`\fs` + strconv.Itoa(i+2) + ` a`)
	}
	for name, src := range map[string]string{
		"link": `{\rtf1{\field{\*\fldinst HYPERLINK "http://a.example/` + long + `"}{\fldrslt ` + strings.Repeat(`b\par `, 100) + `}}}`,
		"font": `{\rtf1{\fonttbl{\f1 ` + long + `;}}\f1` + runs.String() + `}`,
	} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
		_, _, _, err := HTML(ctx, office.NewSource([]byte(src)))
		done()
		if !errors.Is(err, limits.ErrInputTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzHTML(f *testing.F) {
	f.Add([]byte(`{\rtf1{\fonttbl{\f0 Arial;}}\b a\par{\listtext *\tab}\ls1 b\par\trowd\clmgf\cellx9\clmrg\cellx99\intbl\itap2 c\nestcell{\*\nesttableprops\trowd\cellx5\nestrow}\cell\cell\row}`))
	f.Add([]byte(`{\rtf1{\field{\*\fldinst HYPERLINK "x"}{\fldrslt a}}{\pict\wmetafile8 01}{\footnote b}{\shp{\*\shpinst{\shptxt c\par}}}\fromhtml1{\*\htmltag <p>}}`))
	f.Fuzz(func(t *testing.T, src []byte) {
		page, _, _, err := HTML(t.Context(), office.NewSource(src))
		if err == nil && !utf8.ValidString(page) {
			t.Fatal("the page is not UTF-8")
		}
	})
}
