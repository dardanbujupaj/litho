package sheet

import (
	"cmp"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/collate"
)

// asciiOrder holds the characters of ASCII that print in the order of the root
// collation (Unicode Technical Standard 10), a letter for both of its cases: the
// marks, the symbols, the digits, then the letters.
const asciiOrder = " _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$0123456789abcdefghijklmnopqrstuvwxyz"

// asciiPlaces holds the place in [asciiOrder] of each character, from 1, 0 for
// one it does not hold.
var asciiPlaces = func() (places [utf8.RuneSelf]byte) {
	for i := range len(asciiOrder) {
		places[asciiOrder[i]] = byte(i + 1) // fits a byte: under 128
	}
	return places
}()

// collators holds the collators of the texts past ASCII: one is not safe for two
// conversions at once.
var collators = sync.Pool{New: func() any { return newCollator() }}

// compareTexts orders two texts as a spreadsheet does, ignoring case: "~" goes
// before "a", and "é" before "z". Two texts are equal when only their case tells
// them apart.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes TRUE for "~"<"a", "~"<"1",
//     "$"<"0", "_"<"-", "a b"<"ab" and "é"<"z".
func compareTexts(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == b {
		return 0
	}
	if !plain(a) || !plain(b) {
		col := collators.Get().(*collate.Collator)
		defer collators.Put(col)
		return cmp.Or(col.CompareString(a, b), strings.Compare(a, b))
	}
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return cmp.Compare(asciiPlaces[a[i]], asciiPlaces[b[i]])
		}
	}
	return cmp.Compare(len(a), len(b))
}

// plain reports whether [asciiOrder] holds every character of s.
func plain(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf || asciiPlaces[s[i]] == 0 {
			return false
		}
	}
	return true
}
