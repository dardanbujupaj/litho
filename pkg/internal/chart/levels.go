package chart

import (
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/models"
)

// levelSep is a line drawn from a category axis between two
// groups of categories of several levels: at pos along the axis, length
// points long, away from the plot area.
type levelSep struct {
	pos, length float64
}

// stackLevels adds to names, the innermost labels of categories of several
// levels, the labels of levels, outermost first, each under the others of the
// first category of its group. Beside a vertical axis, where a label holds
// one line, an ellipsis stands for them.
//
// # Corpus evidence
//
//   - probe, xlsx: an axis whose c:noMultiLvlLbl is 1 prints "North side"
//     over "Alpha" under the first of two columns and "South side" under
//     the second, a third level under the second, no line between the
//     groups; "North side…" and "South side" beside bars.
func stackLevels(names []string, levels [][]string, vertical bool) {
	for k := len(levels) - 1; k >= 0; k-- {
		for i := range names {
			switch {
			case levels[k][i] == "":
			case !vertical:
				names[i] += "\n" + levels[k][i]
			case !strings.HasSuffix(names[i], "…"):
				names[i] += "…"
			}
		}
	}
}

// levelNames returns the labels of the outer levels of cats, outermost
// first, n each, in the locale loc.
func levelNames(cats Data, n int, loc models.Locale) [][]string {
	out := make([][]string, len(cats.Levels))
	for k, lv := range cats.Levels {
		d := Data{Values: lv}
		out[k] = make([]string, n)
		for i := range min(n, len(lv)) {
			out[k][i] = d.label(i, loc)
		}
	}
	return out
}

// officeLevelPad pads a row of labels of categories of several levels under
// them, in ems of their font size (placeLevels).
const officeLevelPad = 0.074

// placeLevels lays out the labels of d, a category axis across the page
// whose categories have several levels, as LibreOffice prints them: the
// innermost level's labels under each category, one line each, and under
// them a row for each outer level, outermost last, each label centred
// under its group of categories and broken at the group's width. A group
// starts at a category whose label at that level is not empty, or where
// a group of an outer level starts. When a label of any level is wider
// than its room, the innermost labels stand upright. Between the groups
// of each level a line runs from the axis past the rows of that level
// and the levels inside it ([dim.seps]).
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/multilevelcat.ods prints "Categoria 1" to
//     "Categoria 6" under their categories and "2011" to "2013" a row
//     lower, each centred under its two categories; 15.53 pt lines
//     between the categories and 26.81 pt lines between the years, from
//     the axis, against tick marks of 4.25 pt and rows of 11.28 pt.
//   - libreoffice/ods: chart2/tdf107097.ods prints "A" and "B" upright
//     under 35.48 pt categories, "Glasgow" and "Liverpool" broken under
//     their single categories, and "DE", "EN" and "FR" centred under
//     theirs; its lines run 4.25, 15.54 and 26.82 pt from the axis, where
//     this rule draws them 10.9, 33.4 and 44.7 pt long.
//   - probe, ods: multilevelcat with its inner labels "A" to "F" prints
//     them unturned; in a chart 9 cm wide, or with labels "Categoria
//     number 1 of the year", upright, the lines between the categories
//     4.25 pt plus the labels' upright height long, those between the
//     years 11.28 pt longer. tdf107097 with "Gla" and "Liv" for its long
//     cities, or 30 cm wide, prints "A" and "B" unturned, its lines 15.54,
//     26.82 and 38.10 pt long.
//
// Office's rows ([Chart.Rules]) are each as high as its labels, the gap
// between an axis and its labels over them and officeLevelPad under them,
// and its lines run from row to row without a tick mark's length. Its
// innermost labels break between their words as those of one level do, and
// stand upright, thinned where they overlap, when a word is wider than its
// category; an outer label turns nothing. A group is at least a line's
// height a category wide for its label to break in. Beside a vertical axis
// the rows are columns, their gap that of its labels: the innermost labels
// run across the page, the outer ones up it.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O12_templates/BloodPressureTracker_TP10073878.xltx:
//     Excel prints "Morning" and "Evening" at 10 pt, their dates a row
//     lower, in rows of 18.54 pt where the face's line is 11.46 pt high,
//     and lines from the axis past both rows at each category.
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/RelationalPivotA2.xlsx,
//     92 categories of seven levels 2.13 pt apart: rows of 80.69 pt for
//     upright names of 73.6 pt, every sixth printed, then of 68.12 and
//     92.54 pt for labels of five and seven lines of 12.21 pt; the label
//     of one category breaks after two digits, 10.1 pt, of two after
//     four, 20.3 pt.
//   - probe, xlsx: beside bars, "Q1" to "Q3" end 9.28 pt from the axis and
//     the lines between them 0.78 pt past their widest; "2005" and "2006",
//     10 pt high in lines of 12.21 pt, run up a column of 22.23 pt, and
//     "Two thousand six" breaks in two over its four categories.
func (rd *renderer) placeLevels(d *dim, st TextStyle, gap float64) {
	d.labels = d.labels[:0]
	n := min(d.n, len(d.names))
	if n == 0 {
		return
	}
	// edge returns the page position of the boundary before category i.
	edge := func(i int) float64 {
		return d.pixel(math.Max(0, math.Min(1, d.catFrac(float64(i)-0.5))))
	}
	slot := d.slotOn(d.length())
	type group struct {
		a, b int
		b0   *block
	}
	plain := st
	plain.Rotation = 0
	outer := plain
	if d.vertical {
		outer.Rotation = 90
		slot = d.inner.Width * 0.3
	}
	// groups[k] are the groups of level k, outermost first.
	groups := make([][]group, len(d.levels))
	// starts are the categories a group of this level or an outer one
	// starts at.
	starts := make([]bool, n)
	fits := true
	office := rd.officeLayout()
	size := fontSize(st.Size)
	// over and under pad each row; tick is the length of the lines over
	// the first.
	over, under, tick := 0.0, 0.0, tickLength
	if office {
		over, under, tick = gap, float64(officeLevelPad*size), 0
	}
	for k, names := range d.levels {
		start := 0
		for i := 1; i <= n; i++ {
			if i < n && names[i] != "" {
				starts[i] = true
			}
			if i < n && !starts[i] {
				continue
			}
			g := group{a: start, b: i}
			span := math.Abs(edge(i) - edge(start))
			if names[start] != "" {
				if office {
					span = math.Max(span, float64(float64(i-start)*lineHeight(size)))
				} else if one := rd.measure(names[start], plain, 0); one != nil && one.w > span {
					fits = false
				}
				g.b0 = rd.measure(names[start], outer, span)
			}
			groups[k] = append(groups[k], g)
			start = i
		}
	}
	inner := make([]*block, n)
	for i := range n {
		if office {
			inner[i] = rd.measure(d.names[i], plain, slot)
			continue
		}
		inner[i] = rd.measure(d.names[i], plain, 0)
		if inner[i] != nil && inner[i].w > slot {
			fits = false
		}
	}
	if office && !d.vertical {
		items := make([]item, n)
		for i := range n {
			items[i].text = d.names[i]
		}
		fits = !rd.breaksWord(items, inner, plain, slot)
	}
	if !fits && st.Rotation == 0 {
		st.Rotation = 90
	}
	if st.Rotation != 0 && !d.vertical {
		for i := range n {
			inner[i] = rd.measure(d.names[i], st, 0)
		}
	}
	// down is the side of the axis the labels go: +1 below it.
	down := -d.outside
	// put adds the label b at pos along the axis, off from it.
	put := func(b *block, pos, off float64) {
		w, h := b.rotated()
		l := tickLabel{b: b, pos: pos}
		if d.vertical {
			l.cx, l.cy = d.lineAt+float64(d.outside*(off+float64(w/2))), pos
		} else {
			l.cx, l.cy = pos, d.lineAt+float64(down*(off+float64(h/2)))
		}
		d.labels = append(d.labels, l)
	}
	// deep returns how far from the axis b reaches past its near side.
	deep := func(b *block) float64 {
		w, h := b.rotated()
		if d.vertical {
			return w
		}
		return h
	}
	row := 0.0
	for i, b := range inner {
		if b == nil {
			continue
		}
		row = max(row, deep(b))
		put(b, d.pixel(d.catFrac(float64(i))), gap)
	}
	if office {
		d.labels = thin(d.labels, d.vertical)
	}
	d.seps = d.seps[:0]
	depth := over + row + under
	for i := 0; i <= n; i++ {
		d.seps = append(d.seps, levelSep{pos: edge(i), length: tick + depth})
	}
	off := gap + row + under + over
	for k := len(groups) - 1; k >= 0; k-- {
		h := 0.0
		for _, g := range groups[k] {
			if g.b0 != nil {
				h = max(h, deep(g.b0))
			}
		}
		if h == 0 || !office {
			h = max(h, lineHeight(size))
		}
		depth += over + h + under
		for _, g := range groups[k] {
			if g.b0 != nil {
				put(g.b0, (edge(g.a)+edge(g.b))/2, off)
			}
			d.seps = append(d.seps, levelSep{pos: edge(g.a), length: tick + depth})
		}
		if gs := groups[k]; len(gs) > 0 {
			d.seps = append(d.seps, levelSep{pos: edge(gs[len(gs)-1].b), length: tick + depth})
		}
		off += h + under + over
	}
}
