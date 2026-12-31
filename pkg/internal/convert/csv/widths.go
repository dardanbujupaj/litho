package csv

import (
	"context"
	"math"
	"strings"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// The column width arithmetic of Calc's CSV import (sc/source/ui/docshell
// docsh.cxx, ScDocShell::ConvertFrom, and sc/source/core/data
// column2.cxx, ScColumn::GetOptimalColWidth with its "simple text" path):
// each column with content takes the width of its longest string measured
// on a screen device, in pixels, plus the cell margins, two pixels and
// STD_EXTRA_WIDTH.
//
// # Corpus evidence
//
//   - probe, csv: CSVs of one string per column ("a" to twelve "a", "n"
//     to thirty "n") and a row of one value of each detected type print
//     with column widths that this arithmetic gives to 0.03 points: "a"
//     14.08, twelve "a" 73.58, "12/31/26 10:00 AM" 93.62,
//     "1.23456789012346E+019" 122.18 points; a column without content
//     keeps 64 points.
//   - gotenberg/csv: sales.csv's columns print with the widths this
//     arithmetic gives to 0.03 points: "Northwind Traders" 89.78 and
//     "2026-01-10" 58.13 points.
const (
	// screenPPEM is the size in pixels Liberation Sans 10 is measured at
	// on the 96 dpi screen device: 13.33 pixels, rounded to 13.
	screenPPEM = 13
	// screenPPTX is the pixels per twip of the 96 dpi screen (LibreOffice
	// Kit's ScGlobal::nScreenPPTX).
	screenPPTX = 96.0 / 1440
	// marginPixels is the cell's left and right margins, 20 twips each,
	// each truncated to whole pixels, plus the two pixels
	// GetOptimalColWidth adds.
	marginPixels = 2 + 2
	// extraTwips is STD_EXTRA_WIDTH, 2 mm: 113 twips.
	extraTwips = 113
	// maxWidthTwips bounds a width: half of 65,535 twips, the cap
	// GetOptimalColWidth applies.
	maxWidthTwips = 65535 / 2
)

// factorText is the string Calc measures on the printer and on the
// screen to find their ratio (ScDocShell::CalcOutputFactor).
const factorText = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz01234567890123456789"

// columns tracks what the column widths are computed from.
type columns struct {
	list []column
	// show is the text a value shows in the format of a kind: [display]
	// under en-US, the locale's under another.
	show func(k kind, v float64) string
}

// headRows is how many first rows give a column the number format its width
// is measured with ([column.format]).
const headRows = 4

// column is what is kept of a column's fields: the kinds and the fields of
// its first rows until the format they give is known, then its longest string
// so far alone.
type column struct {
	head [headRows]kind
	// first holds the non-empty fields of the first rows, nil once they are
	// measured.
	first []colCell
	// settled is set once the first rows are measured, in the format shown.
	settled bool
	shown   kind
	// best is the longest string, n its UTF-16 length.
	best string
	n    int
}

// colCell is one non-empty field of a column.
type colCell struct {
	text  string
	kind  kind
	value float64
}

// newColumns returns an empty tracker.
func newColumns() *columns { return &columns{show: display} }

// add records the field raw of column col, row row, read as d. The rows come
// in order.
func (c *columns) add(col, row int, raw string, d detected) {
	if col >= len(c.list) {
		c.list = append(c.list, make([]column, col+1-len(c.list))...)
	}
	k := &c.list[col]
	cell := colCell{text: raw, kind: d.kind, value: d.value}
	if row < headRows {
		k.head[row] = d.kind
		k.first = append(k.first, cell)
		return
	}
	k.settle(c.show)
	k.measure(cell, c.show)
}

// settle measures the first rows, once the format they give is known.
func (k *column) settle(show func(kind, float64) string) {
	if k.settled {
		return
	}
	k.settled, k.shown = true, k.format()
	for _, cell := range k.first {
		k.measure(cell, show)
	}
	k.first = nil
}

// standard reports a kind of Calc's standard number format.
func standard(k kind) bool { return k == kText || k == kGeneral }

// format returns the number format the column's width is measured with:
// the first row's, or, when it is the standard format, the first of the
// next three rows' that is not (a header row above typed data).
func (k *column) format() kind {
	for _, h := range k.head {
		if !standard(h) {
			return h
		}
	}
	return kGeneral
}

// measure keeps the string of cell when it is longer than those before it by
// UTF-16 length: a text field's longest line, as it reads, or a value as the
// column's format shows it.
func (k *column) measure(cell colCell, show func(kind, float64) string) {
	if cell.kind != kText {
		k.keep(show(k.shown, cell.value))
		return
	}
	for line := range strings.SplitSeq(cell.text, "\n") {
		k.keep(line)
	}
}

// keep keeps s when it is longer than the longest string so far.
func (k *column) keep(s string) {
	// A UTF-8 text has no fewer bytes than UTF-16 units.
	if len(s) <= k.n {
		return
	}
	if l := u16len(s); l > k.n {
		k.best, k.n = s, l
	}
}

// u16len returns the UTF-16 length of s, the length Calc compares.
func u16len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// widths returns the columns' widths in points, one Column per column
// with content.
func (c *columns) widths(ctx context.Context, fonts *text.Fonts) []sheet.Column {
	if fonts == nil || len(c.list) == 0 {
		return nil
	}
	factor := outputFactor(ctx, fonts)
	if factor <= 0 {
		return nil
	}
	pptx := screenPPTX / factor
	var out []sheet.Column
	for col := range c.list {
		k := &c.list[col]
		k.settle(c.show)
		if k.best == "" {
			continue
		}
		px, ok := pixels(ctx, fonts, k.best)
		if !ok {
			continue
		}
		tw := min(math.Floor(float64(px+marginPixels)/pptx), maxWidthTwips) + extraTwips
		out = append(out, sheet.Column{First: col, Last: col, Width: tw / 20})
	}
	return out
}

// shape returns the advances of s in Liberation Sans at size, without
// kerning, as Calc measures it.
func shape(ctx context.Context, fonts *text.Fonts, s string, size float64) ([]float64, bool) {
	p, _, err := fonts.Shape(ctx, []text.ParagraphRun{{Text: s, Style: text.Style{Families: []string{fontFamily}, Size: size, NoKerning: true}}}, text.ParagraphOptions{})
	if err != nil {
		// A column that cannot be measured keeps the default width; a
		// cancelled ctx fails the conversion at sheet.Convert's check.
		return nil, false
	}
	// Only the advances are kept: the paragraph's items give their charge
	// back as it is dropped.
	defer p.Release()
	adv := make([]float64, p.Len())
	for i := range adv {
		adv[i] = p.Advance(i)
	}
	return adv, true
}

// pixels returns the width of s on the screen device: each glyph's
// advance at [screenPPEM] rounded to whole pixels.
func pixels(ctx context.Context, fonts *text.Fonts, s string) (int, bool) {
	adv, ok := shape(ctx, fonts, s, screenPPEM)
	if !ok {
		return 0, false
	}
	px := 0
	for _, a := range adv {
		px += int(math.Floor(a + 0.5))
	}
	return px, true
}

// outputFactor returns Calc's printer-to-screen ratio: [factorText]'s
// width at 10 points over its width in whole pixels on the screen
// device, a 96 dpi pixel being 0.75 points.
func outputFactor(ctx context.Context, fonts *text.Fonts) float64 {
	adv, ok := shape(ctx, fonts, factorText, fontSize)
	if !ok {
		return 0
	}
	px, ok := pixels(ctx, fonts, factorText)
	if !ok || px == 0 {
		return 0
	}
	sum := 0.0
	for _, a := range adv {
		sum += a
	}
	return sum / (float64(px) * 0.75)
}
