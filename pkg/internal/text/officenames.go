package text

import (
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/officeface"
)

// officeStyleWords are the words a Windows legacy family name ends in
// past its typographic family, lower case and without hyphens: the weight
// names of the OpenType OS/2 usWeightClass (Thin, Extra-light or
// Ultra-light, Light, Medium, Semi-bold or Demi-bold, Extra-bold or
// Ultra-bold, Black or Heavy) and width names of usWidthClass
// (Ultra-condensed to Ultra-expanded), the Semilight, Demilight, Book,
// Hairline, ExtraBlack and Narrow of Windows' own families (Segoe UI
// Semilight, Arial Narrow) and of the faces the rig's references embed,
// and Compressed and Wide. Regular, Bold and Italic are style-linked
// within a family and never part of its name (OpenType 1.9, name table,
// name IDs 1 and 2).
var officeStyleWords = map[string]bool{
	"thin": true, "hairline": true, "extralight": true, "ultralight": true,
	"light": true, "semilight": true, "demilight": true, "book": true,
	"medium": true, "semibold": true, "demibold": true, "extrabold": true,
	"ultrabold": true, "heavy": true, "black": true, "extrablack": true,
	"ultrablack": true, "ultracondensed": true, "extracondensed": true,
	"condensed": true, "semicondensed": true, "semiexpanded": true,
	"expanded": true, "extraexpanded": true, "ultraexpanded": true,
	"narrow": true, "compressed": true, "wide": true,
}

// officeKeyPrefix starts the keys [Fonts.WithOfficeFamilies] indexes
// faces under, a byte no family name a document gives holds, so that no
// other match reaches them.
const officeKeyPrefix = "\x00"

// regularKeyPrefix starts the key of a family that stands in for one of a
// single weight ([officeface.StandIn]): [Fonts.bestInFamily] ranks its faces
// for a regular weight at most, and [synthesis] thickens the face it finds.
const regularKeyPrefix = "\x01"

// officeStyle splits a family name into its typographic family and the
// style words it ends in ([officeStyleWords]), "" for a name ending in
// none or made of them alone. The hyphens of a word do not count.
func officeStyle(name string) (base, style string) {
	words := strings.Fields(name)
	n := len(words)
	for n > 0 && officeStyleWords[strings.ToLower(strings.ReplaceAll(words[n-1], "-", ""))] {
		n--
	}
	if n == 0 || n == len(words) {
		return name, ""
	}
	return strings.Join(words[:n], " "), strings.Join(words[n:], " ")
}

// officeStyleKey returns the key a face answers to as Office names it,
// given its typographic family and its style sub: Windows gives a
// face whose style is more than regular, bold and italic a legacy family
// of its own, the family followed by its style without the italic words,
// "Segoe UI Light" or "Work Sans Light", which Office documents name. ""
// for a face of a style of regular, bold or italic alone, or of a style
// of a word outside [officeStyleWords].
//
// # Corpus evidence
//
//   - libreoffice/pptx sd/n862510_4.pptx: PowerPoint draws the runs of
//     "Segoe UI Light" in Segoe UI Light, the face of typographic family
//     Segoe UI and subfamily Light; Selawik, its stand-in, names that face
//     Selawik and Light.
//   - libreoffice/pptx sd/multicol.pptx: PowerPoint draws "Work Sans
//     Light" in the Light instance of the rig's variable Work Sans, which
//     names no family Work Sans Light.
func officeStyleKey(family, sub string) string {
	var kept []string
	for _, w := range strings.Fields(sub) {
		switch lw := strings.ToLower(strings.ReplaceAll(w, "-", "")); {
		case lw == "italic" || lw == "oblique" || lw == "regular" || lw == "normal" || lw == "roman":
		case officeStyleWords[lw]:
			kept = append(kept, w)
		default:
			return ""
		}
	}
	if len(kept) == 0 || family == "" {
		return ""
	}
	return officeKeyPrefix + familyKey(family+" "+strings.Join(kept, " "))
}

// addOfficeStyled appends, for a name ending in style words
// ([officeStyle]), the keys of the faces Office draws it with when no
// family of that name is installed: the faces of the name itself as a
// legacy family ([officeStyleKey]), then those of the style in each
// metric-compatible alias of its family, Segoe UI Light's in Selawik.
// The family of the exact name and its aliases, listed before, win.
func (l *familyList) addOfficeStyled(name string) {
	base, style := officeStyle(strings.Trim(strings.TrimSpace(name), `"`))
	if style == "" {
		return
	}
	styleKey := familyKey(style)
	l.add(officeKeyPrefix + familyKey(base) + styleKey)
	for _, alias := range metricAliases[familyKey(base)] {
		l.add(officeKeyPrefix + alias + styleKey)
	}
}

// ownFaceMark starts a family name no family stands in for
// ([Fonts.OwnFacesFirst]).
const ownFaceMark = "\x02"

// OwnFacesFirst returns families, a list the source gives whole, such as a
// CSS font-family or a family with its alternate name, so that under Office's
// names ([Fonts.WithOfficeFamilies]) a family without a face draws in the next
// one of the list that has one, not in the family that stands in for it
// ([officeface.StandIn]). A family after which none has a face, before the
// first generic family, keeps its stand-in. It returns a new list when it
// changes one, and families itself otherwise.
func (f *Fonts) OwnFacesFirst(families []string) []string {
	if f == nil || !f.office {
		return families
	}
	end := 0
	for end < len(families) && genericOf(families[end]) == genericNone {
		end++
	}
	has := func(name string) bool {
		key := familyKey(name)
		return f.present(key) || slices.ContainsFunc(metricAliases[key], f.present)
	}
	last := end - 1
	for last > 0 && !has(families[last]) {
		last--
	}
	out := families
	for i := range max(last, 0) {
		if s, _ := officeface.StandIn(strings.Trim(strings.TrimSpace(families[i]), `"`)); s == "" {
			continue
		}
		if &out[0] == &families[0] {
			out = slices.Clone(families)
		}
		out[i] = ownFaceMark + families[i]
	}
	return out
}

// OwnName returns name, one of a list of families, without the mark of
// [Fonts.OwnFacesFirst].
func OwnName(name string) string { return strings.TrimPrefix(name, ownFaceMark) }

// addNamed appends the family name, one a source names, and its
// metric-compatible aliases; under Office's names, those of the face Windows
// draws it in first, the faces of its style ([familyList.addOfficeStyled]),
// and at last the family that stands in for it ([officeface.StandIn]), but
// for a name [Fonts.OwnFacesFirst] marks. The family of the exact name wins.
func (l *familyList) addNamed(name string, office bool) {
	name, marked := strings.CutPrefix(name, ownFaceMark)
	if office {
		if w := officeface.Substitute(familyKey(name)); w != "" {
			l.add(familyKey(name))
			l.addWithAliases(w)
		}
	}
	l.addWithAliases(name)
	if office {
		l.addOfficeStyled(name)
		if marked {
			return
		}
		if s, regular := officeface.StandIn(strings.Trim(strings.TrimSpace(name), `"`)); regular {
			key := familyKey(s)
			l.add(regularKeyPrefix + key)
			for _, alias := range metricAliases[key] {
				l.add(regularKeyPrefix + alias)
			}
		} else if s != "" {
			l.addWithAliases(s)
		}
	}
}

// WithOfficeFamilies returns an index for one conversion of an Office
// document: it matches and lays out as f, except that a family no face
// answers to, whose name ends in a weight or width ([officeStyleWords]),
// resolves as Windows resolves a legacy family name: to the face of that
// typographic family and style, a static face or a named instance of a
// variable font, or to that style of a metric-compatible alias of the
// family; and that Times, Helvetica and Courier, where no face answers to
// them, resolve to Times New Roman, Arial and Courier New, or to a clone of
// one, before a clone of their own; and that a family of Office's without a
// clone resolves to the free one closest to it ([officeface.StandIn]). f is not
// modified. On an index WithOfficeFamilies returned, and
// on nil, it returns f itself.
func (f *Fonts) WithOfficeFamilies() *Fonts {
	if f == nil || f.office {
		return f
	}
	o := f.overlay(f.set, f.plain)
	o.office = true
	return o
}
