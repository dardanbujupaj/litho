package slides

import (
	"testing"
)

// TestFormatNumber_PastRomanNumerals checks that a number Roman numerals do
// not write is reported.
func TestFormatNumber_PastRomanNumerals(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]bool{3999: true, 4000: false} {
		for _, format := range []string{"romanLcPeriod", "romanUcPeriod"} {
			if s, ok := formatNumber(format, n); ok != want {
				t.Errorf("formatNumber(%q, %d) = %q, %v; want %v", format, n, s, ok, want)
			}
		}
	}
}
