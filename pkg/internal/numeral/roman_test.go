package numeral

import "testing"

func TestRoman(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{
		-1: "", 0: "", 1: "I", 4: "IV", 9: "IX", 14: "XIV", 40: "XL", 90: "XC", 444: "CDXLIV",
		1994: "MCMXCIV", 3888: "MMMDCCCLXXXVIII", 3999: "MMMCMXCIX", 4000: "",
	} {
		if got := Roman(n); got != want {
			t.Errorf("Roman(%d) = %q, want %q", n, got, want)
		}
	}
}
