package rtf_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/docx"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// smallPage starts a document of pages of 200 points square, 20 points of
// margin around 160 of text: 32 letters of [testFonts]' first face at 10 points
// a line.
const smallPage = `{\rtf1\ansi\ftnbj\paperw4000\paperh4000\margl400\margr400\margt400\margb400\headery100\footery100` +
	`{\fonttbl{\f0 Test Sans;}{\f1 Test Mono;}}{\colortbl;\red255\green0\blue0;}`

// drawn returns what the pages of src draw, a page after "|": each text at
// its x, from the left of the page, and its baseline, from the top, and each
// picture as its box, in points.
func drawn(t *testing.T, src string) string {
	t.Helper()
	doc, err := docx.ConvertRTF(context.Background(), strings.NewReader(smallPage+src+"}"), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	n := func(v float64) string { return fmt.Sprint(math.Round(v)) }
	var walk func(frags []typeset.Fragment, m typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		at := func(p typeset.Point) string {
			return " " + n(m.A*p.X+m.C*p.Y+m.E) + "," + n(m.B*p.X+m.D*p.Y+m.F)
		}
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				var s strings.Builder
				for i, g := range v.Glyphs {
					if g.GID == 0 {
						s.WriteString("(missing)")
					}
					s.WriteString(v.GlyphText(i))
				}
				if s := strings.TrimSpace(s.String()); s != "" {
					b.WriteString(at(v.Origin) + ":" + s)
				}
			case *typeset.Image:
				b.WriteString(at(typeset.Point{X: v.Rect.X, Y: v.Rect.Y}) + "+" + n(v.Rect.Width) + "x" + n(v.Rect.Height))
			case *typeset.Path:
				if v.Stroke != nil || v.Fill != nil {
					x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
					for _, op := range v.Ops {
						for _, p := range op.P[:map[typeset.OpKind]int{typeset.MoveTo: 1, typeset.LineTo: 1, typeset.CurveTo: 3}[op.Kind]] {
							x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
						}
					}
					b.WriteString(" box" + at(typeset.Point{X: x0, Y: y0}) + "+" + n(x1-x0) + "x" + n(y1-y0))
				}
			case *typeset.Group:
				g := v.Transform
				walk(v.Content, typeset.Matrix{
					A: m.A*g.A + m.C*g.B, B: m.B*g.A + m.D*g.B, C: m.A*g.C + m.C*g.D, D: m.B*g.C + m.D*g.D,
					E: m.A*g.E + m.C*g.F + m.E, F: m.B*g.E + m.D*g.F + m.F,
				})
			}
		}
	}
	for i, pg := range doc.Pages {
		if i > 0 {
			b.WriteString(" |")
		}
		walk(pg.Content, typeset.Identity)
	}
	for _, w := range doc.Warnings {
		b.WriteString(" !" + w.Message)
	}
	return strings.TrimSpace(b.String())
}

// TestConvert_Layout holds where Word prints what RTF says and DOCX seldom
// does.
func TestConvert_Layout(t *testing.T) {
	t.Parallel()
	pict := `\pngblip\picwgoal400\pichgoal200 ` + picture(t, 8, 4)
	// The words a later Word writes to turn Word 97's layout off.
	const later = `\noultrlspc\dntblnsbdb\nospaceforul\expshrtn`
	const edges = `\brdrt\brdrs\brdrw20\brdrl\brdrs\brdrw20\brdrb\brdrs\brdrw20\brdrr\brdrs\brdrw20`
	for _, tc := range []struct{ name, src, want string }{
		{"margins", `\fs20 a\par b\par`, "20,28:a 20,38:b"},
		{"indent stop", `\fs20\li1000\fi-1000 a\tab b\par`, "20,28:a 70,28:b"},
		{"indent stop, tab before", `\fs20\li1000\fi-1000\tx600 a\tab b\par`, "20,28:a 50,28:b"},
		{"default stop before the indent", `\fs20\li2000\fi-2000\tx-400 a\tab b\par`, "20,28:a 56,28:b"},
		{"wide spaces in a row", `\fs20 aaaa aaaa aaaa aaaa aaaa aa            bbb\par`, "20,28:aaaa aaaa aaaa aaaa aaaa aa 20,38:bbb"},
		{"wide spaces wrapped", `\wraptrsp\fs20 aaaa aaaa aaaa aaaa aaaa aa            bbb\par`, "20,28:aaaa aaaa aaaa aaaa aaaa aa 40,38:bbb"},
		{"picture in an endnote", `\fs20 a{\footnote\ftnalt n{\pict` + pict + `}}\par`, "box 20,42+40x1 20,28:a 20,59:n 25,49+20x10"},
		{"page break", `\fs20 a\par\page b\par`, "20,28:a | 20,28:b"},
		{"page break in a paragraph", `\fs20 a\page b\par`, "20,28:a | 20,28:b"},
		{"page break with its paragraph kept", `\spltpgpar\fs20 a\page\par b\par`, "20,28:a | 20,28:b"},
		{"page break and an empty paragraph", `\fs20 a\page\par b\par`, "20,28:a | 20,38:b"},
		{"page break before a section", `\fs20 a\par\page\sect\sectd\sbkpage b\par`, "20,28:a | | 20,28:b"},
		{"continuous section", `\fs20 a\par\sect\sectd\sbknone\cols2 b\par c\par\sect\sectd\sbknone d\par`, "20,38:b 118,38:c 20,28:a 20,48:d"},
		{"columns left unbalanced", `\nocolbal\fs20 a\par\sect\sectd\sbknone\cols2 b\par c\par\sect\sectd\sbknone d\par`, "20,38:b 20,48:c 20,28:a 20,58:d"},
		{"section page numbers", `\fs20 a\sect\sectd\pgnrestart\pgnstarts7{\header\fs20\chpgn\par} b\par\sect\sectd\sbknone c\page d\par`, "20,28:a | 20,44:7 20,54:b 20,64:c | 20,44:8 20,54:d"},
		{"pages numbered from a shared page", `{\header\pard\fs20\chpgn\par}\fs20 a\par\sect\sectd\sbknone\pgnrestart\pgnstarts7{\header\pard\fs20\chpgn\par} b\page c\par`, "20,13:1 20,28:a 20,38:b | 20,44:8 20,54:c"},
		{"frame", `\fs20\pard\absw1000\posx1000\posy1000\phpg\pvpg f\par\pard\fs20 a\par`, "50,58:f 20,28:a"},
		{"frame beside text", `\fs20\pard\absw1000\posx400\posy400\phpg\pvpg\dfrmtxtx100 f\par\pard\fs20 aaaa aaaa aaaa aaaa aaaa\par`, "20,28:f 75,28:aaaa aaaa aaaa aaaa 20,38:aaaa"},
		{"frame of an exact height", `\fs20\pard\absw1000\absh-300\posx1000\posy1000\phpg\pvpg f\par g\par h\par\pard\fs20 a\par`, "50,58:f 50,68:g 50,78:h 20,28:a !a text box of a fixed height leaves out the text it has no room for"},
		{"frame of a least height", `\fs20\pard\absw1000\absh300\posx1000\posy1000\phpg\pvpg f\par g\par h\par\pard\fs20 a\par`, "50,58:f 50,68:g 50,78:h 20,28:a"},
		{"frame of an exact height with a picture", `\fs20\pard\absw1000\absh-100\posx1000\posy1000\phpg\pvpg{\pict` + pict + `}\par\pard\fs20 a\par`, "50,50+20x10 20,28:a"},
		{"bordered frame", `\fs20\pard\absw1000\absh800\posx1000\posy1000\phpg\pvpg` + edges + ` f\par` + `\pard\absw1000\absh800\posx1000\posy1000\phpg\pvpg\li200` + edges + ` g\par\pard\fs20 a\par`, "box 48,51+55x0 box 102,50+0x40 box 48,90+55x0 box 48,50+0x40 50,59:f 60,69:g 20,28:a"},
		{"page break in a frame", `\fs20 a\par\pard\absw1000\posx1000\posy1000\phpg\pvpg f\page g\par\pard\fs20 b\par`, "50,58:fg 20,28:a 20,38:b"},
		{"page number frame in a footer", `{\footer\pard\pvpara\phmrg\posxc\posy0\fs20\chpgn\par\pard\fs20\par}\fs20 a\par`, "98,193:1 20,28:a"},
		{"drop cap", `\fs20\pard\dropcapli2\dropcapt1\sl-480\slmult0\fs48 D\par\pard\fs20 rop cap over two lines of text here\par`, "20,39:D 32,28:rop cap over two lines of text 32,38:here"},
		{"table", `\fs20\trowd\trleft0\cellx1000\cellx2000\pard\intbl a\cell b\cell\row\pard c\par`, "20,28:a 70,28:b 20,38:c"},
		{"picture", `\fs20 a{\pict` + pict + `}\par`, "20,30:a 25,20+20x10"},
		{"picture of an object", `\fs20 a{\object{\result{\pict` + pict + `}}}\par`, "20,30:a 25,20+20x10"},
		{"header drawing from the page", `{\header\pard\fs20 h{\shp{\*\shpinst\shpleft1000\shptop1000\shpright2000\shpbottom1400\shpbxpage\shpbypage{\sp{\sn shapeType}{\sv 202}}{\sp{\sn fLine}{\sv 0}}{\sp{\sn dxTextLeft}{\sv 0}}{\sp{\sn dyTextTop}{\sv 0}}{\shptxt\pard\fs20 t\par}}}\par}\fs20 a\par`, "20,13:h box 50,50+50x20 50,58:t 20,28:a"},
		{"header drawing beside its paragraph", `{\header\pard\fs20 h{\shp{\*\shpinst\shpleft1000\shptop200\shpright2000\shpbottom600\shpbxpage\shpbypara{\sp{\sn shapeType}{\sv 202}}{\sp{\sn fLine}{\sv 0}}{\sp{\sn dxTextLeft}{\sv 0}}{\sp{\sn dyTextTop}{\sv 0}}{\shptxt\pard\fs20 t\par}}}\par}\fs20 a\par`, "20,13:h box 50,15+50x20 50,23:t 20,28:a"},
		{"drop-down", `\fs20{\field{\*\fldinst FORMDROPDOWN {\*\formfield{\fftype2\ffres1{\*\ffname d}{\*\ffl one}{\*\ffl two}}}}{\fldrslt}}\par`, "20,28:two"},
		{"non-breaking hyphen", `\fs20 a\_b\par`, "20,28:a‑b"},
		{"spaces in a row", `\fs20 a  b c\par`, "20,28:a 35,28:b c"},
		{"spaces in a row, later layout", later + `\fs20 a  b c\par`, "20,28:a  b c"},
		{"spaces give way", `\f1\fs20 aaaa aaaa aaaa aaaa aaaa aaa\par`, "20,28:aaaa aaaa aaaa aaaa aaaa aaa"},
		{"spaces do not give way, later layout", later + `\f1\fs20 aaaa aaaa aaaa aaaa aaaa aaa\par`, "20,28:aaaa aaaa aaaa aaaa aaaa 20,38:aaa"},
		{"text a little past the end of a long line", later + `\paperw9800\f1\fs20\ri1 ` + strings.Repeat("aaaa ", 14) + `aaaaa\par`, "20,28:" + strings.Repeat("aaaa ", 14) + "aaaaa"},
		{"text as little past the end of a short line", later + `\f1\fs20\ri2601 aa aa\par`, "20,28:aa 20,38:aa"},
		{"last full stop", `\f1\fs20 aaaa aaaa aaaa aaaa aaaa aa.\par`, "20,28:aaaa aaaa aaaa aaaa aaaa aa."},
		{"comma inside", `\f1\fs20 aaaa aaaa aaaa aaaa aaaa aa, aa\par`, "20,28:aaaa aaaa aaaa aaaa aaaa aa, 20,38:aa"},
		{"tab past the last stop", `\fs20\tx1000 a\tab b\tab c\par`, "20,28:a 70,28:b 92,28:c"},
		{"right tab at the margin", `\fs20\tqr\tx3200 a\tab b\par`, "20,28:a 175,28:b"},
		{"tabs from the indent", `\fs20\li400 a\tab b\par`, "40,28:a 56,28:b"},
		{"frame opening with a page break", `\fs20 a\par\page\pard\absw1000\posx1000\posy1000\phpg\pvpg f\par\pard\fs20 b\par`, "50,58:f 20,28:a 20,38:b"},
		{"frame after a page break", `\fs20 a\par\page\par\pard\absw1000\posx1000\posy1000\phpg\pvpg f\par\pard\fs20 b\par`, "20,28:a | 50,58:f 20,38:b"},
		{"frame at a page's top margin", `\fs20 a\sect\sectd\pard\absw1000\posx1000\posy200\phpg\pvpg f\par\pard\fs20 b\par`, "20,28:a | 50,18:f 20,28:b"},
		{"paragraph of a page break", `\fs20 a\par\page\par b\par`, "20,28:a | 20,38:b"},
		{"page break alone below a full page", `\fs20 a` + strings.Repeat(`\line a`, 15) + `\par\page\par b\par`, "20,28:a 20,38:a 20,48:a 20,58:a 20,68:a 20,78:a 20,88:a 20,98:a 20,108:a 20,118:a 20,128:a 20,138:a 20,148:a 20,158:a 20,168:a 20,178:a | 20,38:b"},
		{"paragraph of a column break", `\cols2\fs20 a\par\column\par b\par`, "20,28:a 118,28:b"},
		{"frame below the end of its page", `\fs20 a` + strings.Repeat(`\line a`, 7) + `\par\pard\absw1000\absh2000\posx600\pvpara\phmrg f\par\pard\fs20 b\par`, "20,28:a 20,38:a 20,48:a 20,58:a 20,68:a 20,78:a 20,88:a 20,98:a | 50,28:f 20,28:b"},
		{"frame in columns", `\cols2\fs20 a\par\column\par\pard\absw800\posx0\posy600\phcol\pvmrg f\par\pard\fs20 b\par`, "20,28:a 118,58:f 118,28:b"},
		{"picture border", `\fs20{\pict{\*\picprop{\sp{\sn fLine}{\sv 1}}{\sp{\sn lineWidth}{\sv 25400}}}` + pict + `}\par`, "20,20+20x10 box 19,19+22x12"},
		{"picture border of the format", `\fs20{\pict\brdrs\brdrw40` + pict + `}\par`, "22,22+20x10 box 21,21+22x12"},
		{"vertical cell", `\fs20\trowd\trrh1000\cltxbtlr\cellx1000\cellx2000\pard\intbl a\cell b\cell\row\pard c\par`, "28,70:a 70,28:b 20,78:c"},
		{"text beside a drawing", `\fs20{\shp{\*\shpinst\shpleft0\shptop0\shpright2800\shpbottom300\shpbxcolumn\shpbypara\shpwr2\shpwrk0{\sp{\sn shapeType}{\sv 202}}{\sp{\sn fLine}{\sv 0}}{\shptxt\pard\fs20 t\par}}}aaaaaaaa b\par`, "20,43:aaaaaaaa b box 20,20+140x15 27,32:t"},
		{"empty paragraph spacing", `\fs20\sb100\sa200 a\par\sb100\sa200 b\par`, "20,33:a 20,58:b"},
		{"automatic spacing", `\htmautsp\fs20\sbauto1\saauto1 a\par b\par`, "20,28:a 20,52:b"},
		{"line numbers", `\linemod1\linex200\fs20 a\par b\par`, "4,28:1 4,38:2 20,28:a 20,38:b"},
		{"footnote in a footnote", `\fs20 a{\super\chftn}{\footnote\pard\fs20 n{\super\chftn}{\footnote m}\par}\par`, "20,28:a 25,28:1 box 20,164+144x1 20,178:n 25,175:1 !a note in another note is left out"},
		{"footnote in a footnote, own marks", `\fs20 a{\footnote\pard\fs20 n{\footnote m}\par}\par`, "20,28:a box 20,164+144x1 20,178:n !a note in another note is left out"},
		{"header in a text box", `\fs20 a{\shp{\*\shpinst\shpleft1000\shptop1000\shpright2000\shpbottom1400{\sp{\sn fLine}{\sv 0}}{\shptxt\fs20{\header h}t\par}}}\par`, "20,28:a box 70,70+50x20 77,82:t !a header or a footer in a text box, a note or another header is left out"},
		{"header of left pages alone", `{\headerl h}\fs20 a\par`, "20,28:a"},
		{"style the sheet lacks", `{\stylesheet{\fs36 Normal;}}{\s96\f1\fs20 a\par}`, "20,28:a"},
		{"size of a style the sheet lacks", `{\stylesheet{\fs36 Normal;}}\s96\f1 a\par`, "20,30:a"},
		{"endnote", `\aenddoc\fs20 a{\super 1}{\footnote\ftnalt\fs20 n}\par b\par`, "box 20,52+40x1 20,28:a 25,25:1 20,38:b 20,67:n"},
	} {
		if got := drawn(t, tc.src); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}
