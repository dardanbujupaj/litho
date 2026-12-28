package symbolfont

import (
	"strings"
	"testing"
	"unicode"
)

func TestRecode(t *testing.T) {
	for _, tc := range []struct {
		char       string
		fams       []string
		draw, text string
		face       string
	}{
		{"•", []string{"Arial"}, "•", "•", "Arial"},
		{"q", []string{"Wingdings"}, "\ue43c", "\uf071", "OpenSymbol"},
		{"\uf06e", []string{"Wingdings"}, "\ue439", "\uf06e", "OpenSymbol"},
		{"\u00a7", []string{"Wingdings"}, "\ue46f", "\uf0a7", "OpenSymbol"},
		{"\uf0b7", []string{"Symbol"}, "\ue12c", "\uf0b7", "OpenSymbol"},
		{"\uf095", []string{"StarBats"}, "\u2022", "\uf095", "OpenSymbol"},
		{"n", []string{"Wingdings 2"}, string(wingDings2Tab['n'-0x20]), "\uf06e", "OpenSymbol"},
		{"\uf0b7", []string{"StarSymbol"}, "\uf0b7", "\uf0b7", "OpenSymbol"},
		{"➢", []string{"Wingdings"}, "➢", "➢", "OpenSymbol"},
		{"\x01", []string{"Symbol"}, "•", "•", "OpenSymbol"},
	} {
		draw, txt, fams := Recode(tc.char, tc.fams)
		if draw != tc.draw || txt != tc.text || len(fams) == 0 || fams[0] != tc.face {
			t.Errorf("Recode(%q, %q) = %q, %q, %q", tc.char, tc.fams, draw, txt, fams)
		}
	}
}

func TestRecodes(t *testing.T) {
	for fam, want := range map[string]bool{"Symbol": true, " Wingdings 2 ": true, "OpenSymbol": false, "Arial": false, "": false} {
		if got := Recodes(fam); got != want {
			t.Errorf("Recodes(%q) = %v, want %v", fam, got, want)
		}
	}
}

func TestLookup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family string
		code   rune
		want   rune
		ok     bool
	}{
		{"StarBats", 0x22, 0x25cf, true},
		{"StarBats", 0xf022, 0x25cf, true},
		{"Star Bats", 0xf095, 0x2022, true},
		{"StarBats", 0x5b, 0, false},
		{"StarBats", 0x10, 0, false},
		{"StarBats", 0x2022, 0, false},
		{"Arial", 0x22, 0, false},
	} {
		if got, ok := Lookup(tc.family, tc.code); got != tc.want || ok != tc.ok {
			t.Errorf("Lookup(%q, %#x) = %#x, %t, want %#x, %t", tc.family, tc.code, got, ok, tc.want, tc.ok)
		}
	}
}

func TestDraw(t *testing.T) {
	t.Parallel()
	// clone covers what Standard Symbols PS covers: the Symbol codes at
	// U+0020 to U+00FE and nothing of their private-use form.
	clone := func(fam string, aliases bool, r rune) bool {
		return fam == "OpenSymbol" || aliases && r >= 0x20 && r <= 0xfe
	}
	// own covers what Symbol itself covers through its symbol cmap.
	own := func(fam string, _ bool, r rune) bool { return fam == "Symbol" && r >= 0xf020 && r <= 0xf0ff }
	// opensymbol covers what OpenSymbol covers, nothing of the symbol
	// fonts; bare covers nothing at all.
	opensymbol := func(fam string, _ bool, _ rune) bool { return fam == "OpenSymbol" }
	bare := func(string, bool, rune) bool { return false }
	// others covers the characters of Unicode in the faces that stand in for
	// OpenSymbol, which covers the checkmark alone.
	others := func(fam string, _ bool, r rune) bool {
		return fam == "OpenSymbol" && r == 0xe4c2 || fam == "Noto Sans Symbols2" && r < 0xe000 || fam == "DejaVu Sans" && r == 0x2192
	}
	arrow := func(fam string, _ bool, r rune) bool { return fam == "DejaVu Sans" && r == 0x25b2 }
	all := []string{"OpenSymbol", "Noto Sans Symbols2", "Noto Sans Symbols", "DejaVu Sans"}
	for _, tc := range []struct {
		name, s, family string
		rule            Rule
		covers          func(string, bool, rune) bool
		want            string
		fams            []string
		changed         bool
	}{
		{"Word, Symbol through its clone", "\uf061\uf0b7", "Symbol", RuleWord, clone, "a\u00b7", nil, true},
		{"Word, Symbol itself", "\uf061\uf0b7", "Symbol", RuleWord, own, "\uf061\uf0b7", nil, false},
		{"Word, Wingdings without a clone", "\uf0fc", "Wingdings", RuleWord, opensymbol, "\ue4c2", []string{"OpenSymbol"}, true},
		{"Word, Symbol without a clone", "\uf061", "Symbol", RuleWord, opensymbol, "\u03b1", []string{"OpenSymbol"}, true},
		{"LibreOffice, Symbol through its clone", "\uf061 a", "Symbol", RuleLibreOffice, clone, "\u03b1 \u03b1", []string{"OpenSymbol"}, true},
		{"LibreOffice, Symbol itself", "\uf061", "Symbol", RuleLibreOffice, own, "\uf061", nil, false},
		{"a text font", "\uf061", "Arial", RuleLibreOffice, opensymbol, "\uf061", nil, false},
		{"Unicode's character in another face", "\uf070", "Wingdings 3", RuleWord, others, "\u25b2", all, true},
		{"Unicode's character by LibreOffice's rule", "p", "Wingdings 3", RuleLibreOffice, others, "\u25b2", all, true},
		{"Unicode's character in the last face", "\uf070", "Wingdings 3", RuleWord, arrow, "\u25b2", all, true},
		{"beside one of OpenSymbol", "\uf0fc\uf02c", "Wingdings", RuleWord, func(fam string, _ bool, r rune) bool {
			return fam == "OpenSymbol" && r == 0xe4c2 || fam == "Noto Sans Symbols2" && r == unicodeSymbols["wingdings"][0x2c-0x20]
		}, "\ue4c2" + string(unicodeSymbols["wingdings"][0x2c-0x20]), all, true},
		{"Unicode's character in no face", "\uf070", "Wingdings 3", RuleWord, bare, "\uf070", nil, false},
		{"OpenSymbol lacking the recoding", "\uf061", "Symbol", RuleLibreOffice, bare, "\uf061", nil, false},
	} {
		got, fams, changed := Draw(tc.s, tc.family, tc.rule, tc.covers)
		if got != tc.want || changed != tc.changed || strings.Join(fams, ",") != strings.Join(tc.fams, ",") {
			t.Errorf("%s: Draw = %q, %v, %t, want %q, %v, %t", tc.name, got, fams, changed, tc.want, tc.fams, tc.changed)
		}
	}
}

// TestUnicode names the characters of the codes of the symbol fonts, and holds
// one for every code a font has a symbol at.
func TestUnicode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family string
		code   rune
		want   rune
	}{
		{"Wingdings 3", 0x70, '▲'},
		{"wingdings3", 0xf070, '▲'},
		{"Wingdings 3", 0x22, '⭢'},
		{"Webdings", 0x4a, '\U0001f3dd'},
		{"Wingdings", 0xfc, '✓'},
		{"Wingdings", 0xfe, '\U0001f5f9'},
		{"Wingdings 2", 0x52, '☑'},
		{"Wingdings 3", 0x1f, 0},
		{"Wingdings 3", 0x170, 0},
		{"Symbol", 0x61, 'α'},
		{"Symbol", 0xb7, '•'},
		{"Symbol", 0x80, 0},
		{"Arial", 0x70, 0},
	} {
		got, ok := Unicode(tc.family, tc.code)
		if got != tc.want || ok != (tc.want != 0) {
			t.Errorf("Unicode(%q, %#x) = %q, %v, want %q", tc.family, tc.code, got, ok, tc.want)
		}
	}
	empty := map[string]int{"symbol": 36, "wingdings": 1, "wingdings2": 8, "wingdings3": 16, "webdings": 1}
	for family, table := range unicodeSymbols {
		none := 0
		for _, r := range table {
			if r == 0 {
				none++
			}
		}
		if none != empty[family] {
			t.Errorf("%s: %d codes without a character, want %d", family, none, empty[family])
		}
		for i, r := range table {
			if r != 0 && (unicode.Is(unicode.Co, r) || r < 0x20) {
				t.Errorf("%s %#x stands for %#x", family, 0x20+i, r)
			}
		}
	}
}
