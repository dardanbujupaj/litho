package rtf

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// lists are the list tables being read (RTF 1.9.1, List Tables).
type lists struct {
	abstract, nums []*ooxml.Element
	// labels and labelNums are those \pn made.
	labels, labelNums []*ooxml.Element
	ids               map[int]int
	// levels are those of the list or the override being read, level the
	// one being read.
	levels    []*ooxml.Element
	level     *listLevel
	id, count int
	over      int32
	overrides []*ooxml.Element
	startAt   bool
}

// maxListLevels is how many levels a list of Word has: what a source states
// past them is no level of its list.
const maxListLevels = 9

// listLevel is a level of a list.
type listLevel struct {
	format, align, follow, start int
	legal, noRestart             bool
	text, places                 string
	// other reads the level's character words too, from [unstated]: it
	// agrees with the level's formatting in what those words state.
	other charProps
}

// unstated differs from a \plain in every property [listLevel.against]
// compares.
var unstated = charProps{flags: ^uint32(0), size: -1, sizeCS: -1, fonts: [4]int32{-2, -2, -2, -2}}

// stateWord reads a word of a list level a second time, into
// [listLevel.other]. A \plain states no property.
func (r *reader) stateWord(w string, v int, on bool) {
	lv, g := r.lists.level, r.group()
	if lv == nil || w == "plain" {
		return
	}
	own := g.char
	g.char = lv.other
	r.charWord(w, v, on)
	lv.other, g.char = g.char, own
}

// against returns base made to differ from c, the level's formatting, in the
// toggles, sizes and fonts its words state, so that its w:rPr writes them
// even where a \plain holds the same.
func (lv *listLevel) against(base charProps, c *charProps) charProps {
	stated := ^(lv.other.flags ^ c.flags) &^ rtlRun
	base.flags = base.flags&^stated | ^c.flags&stated
	if lv.other.size == c.size {
		base.size = ^c.size
	}
	if lv.other.sizeCS == c.sizeCS {
		base.sizeCS = ^c.sizeCS
	}
	for i, f := range c.fonts {
		if lv.other.fonts[i] == f {
			base.fonts[i] = ^f
		}
	}
	return base
}

// listFormats are the number formats of \levelnfc in w:numFmt's names (RTF
// 1.9.1, List Table; ECMA-376 Part 1, 17.18.59 lists them in this order).
var listFormats = [...]string{
	"decimal", "upperRoman", "lowerRoman", "upperLetter", "lowerLetter", "ordinal", "cardinalText", "ordinalText", "hex", "chicago",
	"ideographDigital", "japaneseCounting", "aiueo", "iroha", "decimalFullWidth", "decimalHalfWidth", "japaneseLegal", "japaneseDigitalTenThousand",
	"decimalEnclosedCircle", "decimalFullWidth2", "aiueoFullWidth", "irohaFullWidth", "decimalZero", "bullet", "ganada", "chosung",
	"decimalEnclosedFullstop", "decimalEnclosedParen", "decimalEnclosedCircleChinese", "ideographEnclosedCircle", "ideographTraditional",
	"ideographZodiac", "ideographZodiacTraditional", "taiwaneseCounting", "ideographLegalTraditional", "taiwaneseCountingThousand", "taiwaneseDigital",
	"chineseCounting", "chineseLegalSimplified", "chineseCountingThousand", "decimal", "koreanDigital", "koreanCounting", "koreanLegal", "koreanDigital2",
	"hebrew1", "arabicAlpha", "hebrew2", "arabicAbjad", "hindiVowels", "hindiConsonants", "hindiNumbers", "hindiCounting", "thaiLetters", "thaiNumbers",
	"thaiCounting", "vietnameseCounting", "numberInDash", "russianLower", "russianUpper",
}

func (r *reader) listDest(w string) bool {
	g := r.group()
	if g.dest != inLists && g.dest != inOverrides {
		return false
	}
	l := &r.lists
	switch w {
	case "list":
		l.levels, l.id = nil, 0
		r.onClose(func() {
			n := len(l.abstract)
			if l.ids == nil {
				l.ids = map[int]int{}
			}
			l.ids[l.id] = n
			l.abstract = append(l.abstract, setAttrs(r.el("abstractNum", l.levels...), "abstractNumId", strconv.Itoa(n)))
		})
	case "listlevel":
		l.level = &listLevel{start: 1, other: unstated}
		g.char, g.para, g.slot = r.plain(), r.pard(), -1
		// The level states what differs from the text it numbers.
		base := g.char
		n := len(l.levels)
		if g.dest == inOverrides {
			n = max(l.count-1, 0)
		}
		r.onClose(func() {
			if len(l.levels) < maxListLevels {
				l.levels = append(l.levels, r.levelElem(l.level, n, &base))
			}
		})
	case "leveltext":
		lv := l.level
		if lv == nil {
			return false
		}
		g.charset = r.charset
		r.gather(func(s string) { lv.text = s })
		g.end = r.rawText(func(s string) { lv.text = s })
	case "levelnumbers":
		lv := l.level
		if lv == nil {
			return false
		}
		g.charset = "windows-1252"
		r.gather(func(string) {})
		g.end = r.rawText(func(s string) { lv.places = s })
	case "listoverride":
		l.levels, l.overrides, l.id, l.over, l.count = nil, nil, 0, 0, 0
		r.onClose(func() {
			n, ok := l.ids[l.id]
			if !ok || l.over <= 0 {
				return
			}
			kids := append([]*ooxml.Element{r.val("abstractNumId", strconv.Itoa(n))}, l.overrides...)
			l.nums = append(l.nums, setAttrs(r.el("num", kids...), "numId", num(l.over)))
		})
	case "lfolevel":
		l.levels, l.level, l.startAt = nil, &listLevel{start: -1}, false
		at := l.count
		l.count++
		r.onClose(func() {
			if at >= maxListLevels {
				return
			}
			e := r.attrs("lvlOverride", "ilvl", strconv.Itoa(at))
			if len(l.levels) > 0 {
				e.Children = l.levels[:1]
			} else if l.startAt && l.level.start >= 0 {
				e.Children = []*ooxml.Element{r.val("startOverride", strconv.Itoa(l.level.start))}
			}
			l.overrides = append(l.overrides, e)
			l.levels = nil
		})
	case "listname", "liststylename":
		r.skip()
	}
	return true
}

// rawText returns what ends a group that gathers text whose control
// characters count: gather trims them.
func (r *reader) rawText(done func(s string)) func() {
	b := r.group().text
	return func() { done(strings.TrimSuffix(b.String(), ";")) }
}

func (r *reader) listWord(w string, v int) bool {
	l := &r.lists
	switch w {
	case "listid":
		l.id = v
	case "ls":
		l.over = clamp32(v)
	case "listoverridestartat":
		l.startAt = true
	case "listoverrideformat", "listoverridecount", "listtemplateid", "listhybrid", "listsimple", "leveltemplateid", "levelspace", "levelindent", "lvltentative":
	default:
		if l.level == nil || !strings.HasPrefix(w, "level") {
			return false
		}
		switch lv := l.level; w {
		case "levelnfc", "levelnfcn":
			lv.format = v
		case "leveljc", "leveljcn":
			lv.align = v
		case "levelfollow":
			lv.follow = v
		case "levelstartat":
			lv.start = max(v, 0)
		case "levellegal":
			lv.legal = v != 0
		case "levelnorestart":
			lv.noRestart = v != 0
		}
	}
	return true
}

// levelElem returns the w:lvl of the level lv, the n-th of its list.
func (r *reader) levelElem(lv *listLevel, n int, base *charProps) *ooxml.Element {
	format := "none"
	if lv.format >= 0 && lv.format < len(listFormats) {
		format = listFormats[lv.format]
	}
	kids := []*ooxml.Element{r.val("start", strconv.Itoa(max(lv.start, 0))), r.val("numFmt", format)}
	if lv.noRestart {
		kids = append(kids, r.val("lvlRestart", "0"))
	}
	if lv.legal {
		kids = append(kids, r.el("isLgl"))
	}
	kids = append(kids, r.val("suff", [...]string{"tab", "space", "nothing"}[max(0, min(lv.follow, 2))]),
		r.val("lvlText", levelText(lv.text, lv.places)), r.val("lvlJc", [...]string{"left", "center", "right"}[max(0, min(lv.align, 2))]))
	g := r.group()
	p, none := g.para, r.pard()
	if ppr := r.paraElems(&p, &none); len(ppr) > 0 {
		kids = append(kids, r.el("pPr", ppr...))
	}
	stated := lv.against(*base, &g.char)
	if rpr := r.runProps(&g.char, &stated); len(rpr) > 0 {
		kids = append(kids, r.el("rPr", rpr...))
	}
	return setAttrs(r.el("lvl", kids...), "ilvl", strconv.Itoa(n))
}

// levelText returns the w:lvlText of a \leveltext, whose first character
// counts the others, and of a \levelnumbers, which says at which of them the
// number of a level stands, written as the level's index.
func levelText(text, places string) string {
	at := map[int]bool{}
	for _, p := range places {
		at[int(p)] = true
	}
	var b strings.Builder
	n := -1
	for i, c := range []rune(text) {
		if i == 0 {
			n = int(c)
			continue
		}
		if i > n {
			break
		}
		if at[i] || c < 9 {
			b.WriteByte('%')
			b.WriteString(strconv.Itoa(int(c&0xF) + 1))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// numbering returns the w:numbering of the source, nil for one without
// lists.
func (r *reader) numbering() *ooxml.Element {
	l := &r.lists
	if len(l.nums)+len(l.labelNums) == 0 {
		return nil
	}
	return r.el("numbering", slices.Concat(l.abstract, l.labels, l.nums, l.labelNums)...)
}
