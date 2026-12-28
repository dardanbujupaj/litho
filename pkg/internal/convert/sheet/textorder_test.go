package sheet

import "testing"

// TestCompareTexts_ASCII checks the order of the characters of ASCII against the
// collation it is that of.
func TestCompareTexts_ASCII(t *testing.T) {
	t.Parallel()
	col := newCollator()
	for a := byte(' '); a < 0x7f; a++ {
		for b := byte(' '); b < 0x7f; b++ {
			if got, want := compareTexts(string(rune(a)), string(rune(b))), col.CompareString(string(rune(a)), string(rune(b))); got != want {
				t.Errorf("%q against %q: %d, want %d", a, b, got, want)
			}
		}
	}
}

// TestCompareTexts puts the marks and the symbols before the digits and the
// letters, and a letter with an accent beside the one without.
func TestCompareTexts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"~", "a", -1},
		{"~", "1", -1},
		{"_x", "A", -1},
		{"1", "a", -1},
		{"a b", "ab", -1},
		{"ab", "a", 1},
		{"É", "z", -1},
		{"É", "é", 0},
		{"e", "é", -1},
		{"ABC", "abc", 0},
		{"a\x01b", "ab", -1},
		{"", "a", -1},
	} {
		if got := compareTexts(tc.a, tc.b); got != tc.want {
			t.Errorf("%q against %q: %d, want %d", tc.a, tc.b, got, tc.want)
		}
		if got := compareTexts(tc.b, tc.a); got != -tc.want {
			t.Errorf("%q against %q: %d, want %d", tc.b, tc.a, got, -tc.want)
		}
	}
	doc := functionsDoc(`"~"<"a"`)
	doc.ExcelRules = true
	if got := computedFunctions(t, doc)[0]; got != "TRUE" {
		t.Errorf(`"~"<"a" = %s`, got)
	}
	cell := textCell(0, "~x", nil)
	if rule := (&Rule{Operator: "lessThan", Values: []Value{{Kind: Text, Text: "a"}}}); !cellIs(rule, &cell) {
		t.Error("a rule puts ~x after a")
	}
}
