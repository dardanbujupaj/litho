package rtf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// write writes e as local(name=value …)[text kids…], without the elements
// and attributes tests have no use for.
func write(b *strings.Builder, e *ooxml.Element) {
	b.WriteString(e.Local)
	for _, a := range e.Attrs {
		if a.Name.Local != "space" {
			fmt.Fprintf(b, " %s=%s", a.Name.Local, a.Value)
		}
	}
	if len(e.Children) == 0 && e.Text == "" {
		return
	}
	b.WriteString("[" + e.Text)
	for i, k := range e.Children {
		if i > 0 {
			b.WriteString(", ")
		}
		write(b, k)
	}
	b.WriteString("]")
}

// read returns the reader of src after it read it all.
func read(t testing.TB, src string) *reader {
	t.Helper()
	r := newReader(context.Background(), office.NewSource([]byte(src)))
	if err := r.read(); err != nil {
		t.Fatalf("%.60s: %v", src, err)
	}
	if err := r.assemble(); err != nil {
		t.Fatalf("%.60s: %v", src, err)
	}
	return r
}

// part returns the elements of the part name read from src, "" for none.
func part(t testing.TB, src, name string) string {
	t.Helper()
	r := read(t, src)
	if !r.pkg.Has(name) {
		return ""
	}
	root, err := r.pkg.ParseXML(context.Background(), name, nil)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	write(&b, root)
	return b.String()
}

func TestRead(t *testing.T) {
	const main, notes, ends, numbers, settings = mainPart, "word/footnotes.xml", "word/endnotes.xml", "word/numbering.xml", "word/settings.xml"
	for _, tc := range []struct {
		name, in, part string
		// want are pieces the part holds, not those it does not.
		want, not []string
	}{
		{"formatting of a group", `{\rtf1 a{\b\i0\fs30 b}c}`, main, []string{"t[a]", "b, ", "sz val=30", "t[b]", "t[c]"}, nil},
		{"a word of a group ends with it", `{\rtf1 {\b a}b}`, main, []string{"r[t[b]]"}, nil},
		{"unknown destination", `{\rtf1 a{\*\nosuch b}c}`, main, []string{"t[ac]"}, nil},
		{"entry of a table of contents", `{\rtf1 a{\tc b\tcl1}{\v{\tc c}}}`, main, []string{"t[ab]", "vanish"}, nil},
		{"unknown word", `{\rtf1 a\nosuch5 b}`, main, []string{"t[ab]"}, nil},
		{"code page of a font", `{\rtf1{\fonttbl{\f1\fcharset204 Arial Cyr;}}\f1\'cf\'f0}`, main, []string{"t[Пр]", "ascii=Arial"}, nil},
		{"Unicode and its fallback", `{\rtf1\uc2 \u8364\'80\'80x}`, main, []string{"t[€x]"}, nil},
		{"paragraph after a character without a fallback", `{\rtf1 a\u8212\par b\u8212\tab c\u8212\
d}`, main, []string{"t[a—]", "p[r[t[b—], tab, t[c—]", "p[r[t[d]"}, nil},
		{"cell after a character without a fallback", `{\rtf1\trowd\cellx1000\cellx3000\intbl a\u8212\cell b\u8212\cell\row}`, main, []string{"t[a—]", "t[b—]"}, []string{"t[a—b"}},
		{"character style of a text", `{\rtf1 a{\*\cs15\b b}{\*\ds1 c}}`, main, []string{"rPr[b], t[b]", "t[c]"}, nil},
		{"styles of characters, sections and tables", `{\rtf1{\stylesheet{\s0\sa200 Normal;}{\*\cs10\additive A;}{\*\ds11 B;}{\*\ts12\tsrowd C;}{\*\nosuch D;}{}}a}`, "word/styles.xml", []string{"style type=paragraph styleId=P0 default=1[name val=Normal, pPr[spacing", "styleId=C10[name val=A"}, []string{"name val=B", "name val=D"}},
		{"spacing past what a word holds", `{\rtf1\expnd500000000 a}`, main, []string{"spacing val=32767"}, nil},
		{"fallback inside a character's group", `{\rtf1{\upr{a}{\*\ud{\u8364 ?}}}}`, main, []string{"t[€]"}, []string{"t[a"}},
		{"spacing taken back", `{\rtf1\expnd4 a\expnd0 b\expnd8 c\expndtw22\expnd4 d}`, main, []string{"spacing val=20], t[a]", "r[t[b]]", "spacing val=40], t[c]", "spacing val=22], t[d]"}, nil},
		{"color", `{\rtf1{\colortbl;\red255\green0\blue16;}\cf1 a}`, main, []string{"color val=FF0010"}, nil},
		{"paragraphs", `{\rtf1\qc a\par\pard b\par}`, main, []string{"jc val=center", "t[a]", "t[b]"}, nil},
		{"line ends as bytes", `{\rtf1 a\'0db}`, main, []string{"t[a]", "t[b]"}, []string{"t[ab]"}},
		{"last paragraph without an end", `{\rtf1\qc a}`, main, []string{"jc val=center"}, nil},
		{"text after the document", `{\rtf1 a}b}`, main, []string{"t[a]"}, []string{"t[b]"}},
		{"cell", `{\rtf1\trowd\cellx1000\cellx3000\intbl a\cell b\cell\row}`, main, []string{"gridCol w=1000", "gridCol w=2000", "t[a]", "t[b]"}, nil},
		{"merged cells", `{\rtf1\trowd\clmgf\cellx1000\clmrg\cellx3000\intbl a\cell\cell\row}`, main, []string{"tcW w=3000", "t[a]"}, []string{"tcW w=1000"}},
		{"rows of other edges", `{\rtf1\trowd\cellx1000\cellx3000\intbl a\cell b\cell\row\trowd\cellx2000\cellx3000\intbl c\cell d\cell\row}`, main, []string{"gridSpan val=2"}, nil},
		{"nested table", `{\rtf1\intbl\itap2 a\nestcell{\*\nesttableprops\trowd\cellx500\nestrow}\itap1 b\cell{\trowd\cellx2000\row}}`, main, []string{"tc[", "tbl[tblPr", "t[a]", "t[b]"}, nil},
		{"footnote on its page", `{\rtf1\ftnbj a{\super\chftn}{\footnote{\super\chftn} n}}`, notes, []string{"footnoteRef", "t[ n]"}, nil},
		{"symbol field with its result", `{\rtf1{\fonttbl{\f1\fcharset2 Symbol;}}{\field{\*\fldinst SYMBOL 183 \\f "Symbol"}{\fldrslt\f1\'b7}}}`, main, []string{"t[\uf0b7]"}, []string{"sym "}},
		{"footnote without a place", `{\rtf1 a{\super\chftn}{\footnote{\super\chftn} n}}`, ends, []string{"endnoteRef", "t[ n]"}, nil},
		{"text before a footnote", `{\rtf1{\stylesheet{\s0\fs24 Normal;}{\s15\fs20 note;}}\pard\plain\fs20 a{\super\chftn{\footnote\pard\plain\s15\fs20 n}}}`, main, []string{"r[rPr[sz val=20, szCs val=20], t[a]]"}, nil},
		{"text before a comment", `{\rtf1{\stylesheet{\s0\fs24 Normal;}{\s15\fs20 note;}}\pard\plain\fs20 a{\*\annotation\pard\plain\s15\fs18 n}}`, main, []string{"r[rPr[sz val=20, szCs val=20], t[a], commentReference"}, nil},
		{"field", `{\rtf1{\field{\*\fldinst HYPERLINK "http://a.example"}{\fldrslt b}}}`, main, []string{"fldCharType=begin", `instrText[HYPERLINK "http://a.example"]`, "t[b]", "fldCharType=end"}, nil},
		{"locked field", `{\rtf1{\field\fldlock{\*\fldinst DATE}{\fldrslt b}}}`, main, []string{"fldCharType=begin fldLock=1"}, nil},
		{"symbol field", `{\rtf1{\field{\*\fldinst SYMBOL 253 \\f "Wingdings"}{\fldrslt}}}`, main, []string{"sym font=Wingdings char=fd"}, nil},
		{"bookmark", `{\rtf1{\*\bkmkstart x}a{\*\bkmkend x}}`, main, []string{"bookmarkStart", "name=x", "bookmarkEnd"}, nil},
		{"deleted text", `{\rtf1{\*\revtbl{Unknown;}{Ada;}}{\deleted\revauthdel1 a}}`, main, []string{"del ", "author=Ada", "delText[a]"}, nil},
		{"list", `{\rtf1{\*\listtable{\list{\listlevel\levelnfc23{\leveltext\'01\u8226 ?;}{\levelnumbers;}}\listid7}}{\*\listoverridetable{\listoverride\listid7\ls1}}{\listtext x}\ls1 a}`, main, []string{"numId val=1", "t[a]"}, []string{"t[x"}},
		{"list of a large id", `{\rtf1{\*\listtable{\list{\listlevel\levelnfc0{\leveltext\'02\'00.;}{\levelnumbers\'01;}}\listid1126700996}{\list{\listlevel\levelnfc23{\leveltext\'01\u8226 ?;}{\levelnumbers;}}\listid1541432073}}{\*\listoverridetable{\listoverride\listid1126700996\ls4}}\ls4 a}`, numbers, []string{"num numId=4[abstractNumId val=0"}, nil},
		{"unnumbered paragraph of a list", `{\rtf1 {\*\pn\pnlvlcont\pndec}a}`, main, nil, []string{"numPr"}},
		{"font of an old printer", `{\rtf1{\fonttbl{\f1\fmodern Prestige 12cpi;}}\f1 a}`, "word/fontTable.xml", []string{"font name=Prestige 12cpi[altName val=Courier New"}, nil},
		{"font of Office's", `{\rtf1{\fonttbl{\f1\fswiss Aptos;}{\f2\fswiss Calibri Light;}}\f1 a}`, "word/fontTable.xml", []string{"font name=Aptos"}, []string{"altName"}},
		{"layout of an old Word", `{\rtf1\nolead a}`, settings, []string{"noLeading", "balanceSingleByteDoubleByteWidth", "ulTrailSpace", "spaceForUL", "doNotExpandShiftReturn"}, nil},
		{"layout of a later Word", `{\rtf1\noultrlspc\dntblnsbdb\nospaceforul\expshrtn a}`, settings, nil, []string{"balanceSingleByteDoubleByteWidth", "ulTrailSpace", "spaceForUL", "doNotExpandShiftReturn"}},
		{"frame at its paragraph", `{\rtf1\posxc\nowrap a}`, main, []string{"framePr wrap=around hAnchor=text vAnchor=text xAlign=center"}, nil},
		{"frame after a text box formatted alike", `{\rtf1{\shp{\*\shpinst{\shptxt\pard\absw2000 a\par}}}\pard\absw2000 a\par}`, main, []string{"framePr w=2000"}, nil},
		{"borders of a row", `{\rtf1\trowd\trbrdrt\brdrs\brdrw10\clbrdrb\brdrs\brdrw20\cellx1000\intbl a\cell\row}`, main, []string{"tcBorders[bottom val=single"}, []string{"tblBorders", "top val=single"}},
		{"list level", `{\rtf1{\*\listtable{\list{\listlevel\levelnfc0{\leveltext\'03(\'00);}{\levelnumbers\'02;}}\listid7}}{\*\listoverridetable{\listoverride\listid7\ls1}}\ls1 a}`, numbers, []string{"numFmt val=decimal", "lvlText val=(%1)"}, nil},
		{"list level that states what a plain holds", `{\rtf1\deff0{\fonttbl{\f0 Courier New;}}{\*\listtable{\list{\listlevel\levelnfc0\f0\b0\fs24{\leveltext\'02\'00.;}{\levelnumbers\'01;}}\listid7}}{\*\listoverridetable{\listoverride\listid7\ls1}}\ls1 a}`, numbers, []string{"rPr[rFonts ascii=Courier New hAnsi=Courier New, b val=0, sz val=24, szCs val=24]"}, nil},
		{"legacy list", `{\rtf1{\pntext 4)\tab}{\*\pn\pnlvlbody\pndec\pnstart4{\pntxta )}}a\par}`, numbers, []string{"start val=4", "lvlText val=%1)"}, nil},
		{"legacy list's own label", `{\rtf1{\pntext 4)\tab}{\*\pn\pnlvlbody\pndec{\pntxta )}}a\par}`, main, []string{"t[a]"}, []string{"4)"}},
		{"legacy list in bold italics", `{\rtf1{\pntext 4)\tab}{\*\pn\pnlvlbody\pndec\pnb1\pni1\pnstart4{\pntxta )}}a\par}`, numbers, []string{"rPr[b val=1, i val=1]"}, nil},
		{"legacy list across a footnote", `{\rtf1{\*\pn\pnlvlbody\pndec}a{\footnote n}\par{\*\pn\pnlvlbody\pndec}b\par}`, numbers, []string{"num numId=1048577"}, []string{"1048578"}},
		{"page", `{\rtf1\paperw5000\paperh6000\margl100 a}`, main, []string{"pgSz w=5000 h=6000", "left=100", "right=1440"}, nil},
		{"page Word takes no", `{\rtf1\paperw5000\sectd\pgwsxn40000\pghsxn1 a}`, main, []string{"pgSz w=5000 h=15840"}, nil},
		{"sections", `{\rtf1\sectd\sbkcol\cols2 a\sect\sectd b}`, main, []string{"type val=nextColumn", "cols num=2"}, nil},
		{"facing pages", `{\rtf1\facingp a}`, settings, []string{"evenAndOddHeaders"}, nil},
		{"section words outside the body", `{\rtf1\vertalb a{\header\vertalc h}}`, main, []string{"vAlign val=bottom"}, []string{"vAlign val=center"}},
		{"picture", `{\rtf1{\pict\pngblip\picwgoal1440\pichgoal720 89504e47}}`, main, []string{"drawing[inline", "extent cx=914400 cy=457200", "blip embed="}, nil},
		{"picture of an unscaled size", `{\rtf1{\pict\pngblip\picwgoal1440\pichgoal720\picscalex50 89504e47}}`, main, []string{"extent cx=457200 cy=457200"}, nil},
		{"picture of numbers out of range", `{\rtf1{\pict\pngblip\picw2147483647\pich20\piccropl-2147483648\piccropr-2147483648 89504e47}}`, main, []string{"cy=190500"}, []string{"cx=0 "}},
		{"picture in another format as well", `{\rtf1{\*\shppict{\pict\pngblip\picwgoal10\pichgoal10 89}}{\nonshppict{\pict\wmetafile8\picwgoal10\pichgoal10 01}}}`, main, []string{"drawing"}, []string{"drawing[inline[extent cx=6350 cy=6350, docPr id=2"}},
		{"shape", `{\rtf1{\shp{\*\shpinst\shpleft100\shptop0\shpright300\shpbottom200{\sp{\sn shapeType}{\sv 1}}{\sp{\sn fillColor}{\sv 255}}{\shptxt a}}{\shprslt b}}}`, main, []string{"fillcolor=#FF0000", "t[a]"}, []string{"t[b]"}},
		{"legacy drawing", `{\rtf1{\*\do\dobxpage\dobypage\dodhgt1\dprect\dpx100\dpy200\dpxsize300\dpysize400}}`, main, []string{"margin-left:5pt", "position-vertical-relative:page"}, nil},
		{"footnote of a header", `{\rtf1\ftnbj{\header h{\footnote n}}a}`, notes, []string{"t[n]"}, nil},
		{"comment in a note", `{\rtf1\ftnbj a{\footnote n\chatn{\*\annotation c}}}`, notes, []string{"t[n]", "commentReference id=c0"}, nil},
		{"shape behind the text", `{\rtf1{\shp{\*\shpinst\shpleft100\shptop0\shpright300\shpbottom200\shpz5\shpfblwtxt1{\sp{\sn shapeType}{\sv 1}}}}}`, main, []string{"z-index:-503316475"}, nil},
		{"shape behind the text of the highest order", `{\rtf1{\shp{\*\shpinst\shpleft100\shptop0\shpright300\shpbottom200\shpz2147483647\shpfblwtxt1{\sp{\sn shapeType}{\sv 1}}}}}`, main, []string{"z-index:-1;"}, nil},
		{"comment of a text box", `{\rtf1{\shp{\*\shpinst{\shptxt a\chatn{\*\annotation c}}}}}`, "word/comments.xml", []string{"t[c]"}, nil},
		{"primitive in the text of a text box", `{\rtf1{\*\do\dptxbx{\dptxbxtext a\dpx20\dpxsize60\dprect b}\dpx40\dpxsize80\dpline\dpx60\dpxsize90}}`, main, []string{"rect", "margin-left:1pt;margin-top:0pt;width:3pt", "t[ab]", "margin-left:2pt;margin-top:0pt;width:4pt", "margin-left:3pt;margin-top:0pt;width:4.5pt"}, nil},
		{"math without its runs", `{\rtf1{\*\moMath a{\mf{\mfPr x{\mtype lin}}y{\mnum b}{\mden {\mr c}d}}}}`, main, []string{"oMath[r[t[a]], f[fPr[type val=lin], num[r[t[b]]], den[r[", "t[c]], r[t[d]]]], r[t[y]]]"}, []string{"t[x"}},
		{"math", `{\rtf1{\mmath{\*\moMath{\mf{\mnum{\mr a}}{\mden{\mr b}}}}}}`, main, []string{"oMath[", "num[r[", "den[r["}, nil},
	} {
		got := part(t, tc.in, tc.part)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in %s", tc.name, want, got)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(got, not) {
				t.Errorf("%s: %q in %s", tc.name, not, got)
			}
		}
	}
}

// TestRead_Hostile reads sources made to exhaust a reader: each ends with
// its content or with an error of the limits, within the memory budget.
func TestRead_Hostile(t *testing.T) {
	many := func(s string, n int) string { return strings.Repeat(s, n) }
	const n = 200_000
	for _, tc := range []struct {
		name, in string
		// refused is set for a source past a limit.
		refused bool
	}{
		{"deep groups", `{\rtf1 ` + many("{", n) + "a" + many("}", n) + "}", true},
		{"groups left open", `{\rtf1 ` + many("{", n), true},
		{"groups closed twice", `{\rtf1 a` + many("}", n) + "b", false},
		{"binary data without an end", `{\rtf1{\pict\pngblip\bin2147483647 ` + many("x", n), false},
		{"numbers out of range", `{\rtf1\fs-2147483648\li2147483647\ansicpg-1\uc2147483647\u2147483647 a\trowd\cellx2147483647\cellx-2147483648\intbl a\cell\cell\row}`, false},
		{"code pages that do not exist", `{\rtf1\ansicpg99999{\fonttbl{\f1\fcharset99 A;}{\f2\cpg-7 B;}}\f1\'ff\f2\'ff}`, false},
		{"tables nested in tables", `{\rtf1 ` + many(`\itap2147483647\intbl a\nestcell`, 100) + `}`, true},
		{"tables of growing depth", func() string {
			var b strings.Builder
			b.WriteString(`{\rtf1`)
			for i := range 5000 {
				fmt.Fprintf(&b, `\intbl\itap%d a\nestcell`, i)
			}
			return b.String()
		}(), true},
		{"shapes in shapes", `{\rtf1` + many(`{\shp{\*\shpinst{\shptxt a`, 5000), true},
		{"shape groups in shape groups", `{\rtf1` + many(`{\shpgrp{\*\shpinst`, 5000), true},
		{"drawings in drawings", `{\rtf1` + many(`{\do\dptxbx{\dptxbxtext a`, 5000), true},
		{"footnotes in footnotes", `{\rtf1` + many(`{\footnote a`, 5000), false},
		{"fields in fields", `{\rtf1` + many(`{\field{\*\fldinst PAGE}{\fldrslt a`, 5000), false},
		{"math in math", `{\rtf1{\mmath` + many(`{\mrad{\me`, 5000), false},
		{"labels", `{\rtf1` + many(`{\*\pn\pnlvlbody\pndec\pnstart1}a\par{\*\pn\pnlvlbody\pndec\pnstart2}a\par`, 10_000), false},
		{"cells", `{\rtf1\trowd` + many(`\cellx1`, n) + many(`\cell`, n) + `\row}`, false},
		{"styles", `{\rtf1{\stylesheet` + many(`{\s1 A;}`, n) + `}a}`, false},
		{"fonts", func() string {
			var b strings.Builder
			b.WriteString(`{\rtf1{\fonttbl`)
			for i := range n {
				fmt.Fprintf(&b, `{\f%d A;}`, i)
			}
			return b.String() + "}a}"
		}(), false},
		{"colors", `{\rtf1{\colortbl` + many(";", 2_000_000) + `}a}`, false},
		{"points of a legacy drawing", `{\rtf1{\*\do\dppolyline` + many(`\dpptx1\dppty1`, n) + `}a}`, false},
		{"points of a shape", `{\rtf1{\shp{\*\shpinst{\sp{\sn pVerticies}{\sv 8;9` + many(";(1,1)", n) + `}}}}a}`, false},
		{"properties of a shape", func() string {
			var b strings.Builder
			b.WriteString(`{\rtf1{\shp{\*\shpinst`)
			for i := range 3000 {
				fmt.Fprintf(&b, `{\sp{\sn p%d}{\sv 1}}`, i)
			}
			return b.String() + "}}a}"
		}(), false},
		{"a font of a large number", `{\rtf1{\fonttbl{\f2147483647 A;}}{\stylesheet{\s2147483647 S;}}\f2147483647\cf2147483647\s2147483647 a}`, false},
		{"pictures without data", `{\rtf1` + many(`{\pict\pngblip  }`, 3*n) + `}`, false},
		{"pictures in one shape", `{\rtf1{\shp{\*\shpinst` + many(`{\pict 00}`, 3*n) + `}}}`, true},
		{"cells of rows in rows", `{\rtf1` + many(`{\*\nesttableprops`+many(`\cellx1`, 10_000), 200), true},
		{"tabs", `{\rtf1` + many(`\tx1`, n) + ` a}`, false},
	} {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 256 << 20})
		r := newReader(ctx, office.NewSource([]byte(tc.in)))
		err := r.read()
		if err == nil {
			err = r.assemble()
		}
		done()
		if tc.refused != errors.Is(err, limits.ErrInputTooLarge) || !tc.refused && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// TestRead_Linear checks that a source nested in itself, or that adds to one
// element, takes a time of the order of one of as many words that does not.
func TestRead_Linear(t *testing.T) {
	const n = 60_000
	many := func(s string) string { return strings.Repeat(s, n) }
	timed := func(src string) time.Duration {
		best := time.Hour
		for range 2 {
			r := newReader(t.Context(), office.NewSource([]byte(src)))
			start := time.Now()
			if err := r.read(); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	for _, tc := range []struct{ name, in, flat string }{
		{"a run of math", `{\rtf1{\*\moMath{\mr ` + many(`\~\~`) + `}}}`, `{\rtf1` + many(`{\*\moMath{\mr \~\~}}`) + `}`},
		{"groups of a legacy drawing", `{\rtf1{\*\do` + many(`\dpgroup\dpysize1`) + `}}`, `{\rtf1{\*\do` + many(`\dpgroup\dpysize1\dpendgroup`) + `}}`},
		{"primitives of a legacy drawing's groups", `{\rtf1{\*\do` + many(`\dpgroup\dpysize1`) + many(`\dppolyline`) + `}}`, `{\rtf1{\*\do` + many(`\dpgroup\dpysize1\dpendgroup`) + many(`\dppolyline`) + `}}`},
		{"fields in fields", `{\rtf1` + many(`{\field`) + many(`}`) + `}`, `{\rtf1` + many(`{\field}`) + `}`},
	} {
		if got, flat := timed(tc.in), timed(tc.flat); got > 8*flat {
			t.Errorf("%s: %v, and %v for as many apart", tc.name, got, flat)
		}
	}
}

// TestPicture_Data checks where the data of a picture starts: at its first
// digit after the control words and the groups that describe it.
func TestPicture_Data(t *testing.T) {
	for _, src := range []string{
		`{\pict\pngblip 8950}`,
		`{\pict \pngblip\picw16 8950}`,
		`{\pict{\*\picprop} \pngblip\picwgoal10\pichgoal10 8950}`,
		"{\\pict\n{\\*\\picprop}\n\\pngblip\\picscalex99\n{\\*\\blipuid 89ab}\n89\n50}",
		`{\pict\pngblip{\blipuid 89ab}8950}`,
		`{\pict\pngblip 8950\par}`,
	} {
		r := read(t, `{\rtf1`+src+`}`)
		got, err := r.pkg.Read(t.Context(), "word/media/picture1")
		if err != nil || string(got) != "\x89\x50" {
			t.Errorf("%s: %x, %v", src, got, err)
		}
	}
}

// TestRead_NotePictures checks that the picture of a note is related to the
// part the note ends in.
func TestRead_NotePictures(t *testing.T) {
	for _, tc := range []struct{ src, part string }{
		{`{\footnote{\pict\pngblip 8950}}`, "word/endnotes.xml"},
		{`\ftnbj{\footnote{\pict\pngblip 8950}}`, "word/footnotes.xml"},
	} {
		r := read(t, `{\rtf1 a`+tc.src+`}`)
		if rels, err := r.pkg.Relationships(t.Context(), tc.part); err != nil || len(rels) != 1 {
			t.Errorf("%s: %d relationships of %s, %v", tc.src, len(rels), tc.part, err)
		}
	}
}
