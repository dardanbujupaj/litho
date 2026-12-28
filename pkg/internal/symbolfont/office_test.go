package symbolfont

import "testing"

func TestOfficeAdvance(t *testing.T) {
	for _, tc := range []struct {
		family string
		code   rune
		want   float64
		ok     bool
	}{
		{"Wingdings", 0xA7, 0.458, true},
		{"Wingdings", 0xF0A7, 0.458, true},
		{"Wingdings 2", 0x97, 0.554, true},
		{" wingdings2 ", 0xF097, 0.554, true},
		{"Symbol", 0xB7, 0.46, true},
		{"Wingdings", 0x20, 0, false},
		{"Webdings", 0x21, 1, true},
		{"Wingdings 3", 0x7D, 0.53, true},
		{"Arial", 0x6C, 0, false},
		{"Wingdings", 0x2022, 0, false},
	} {
		got, ok := OfficeAdvance(tc.family, tc.code)
		if ok != tc.ok || got != tc.want {
			t.Errorf("OfficeAdvance(%q, %#x) = %v, %v; want %v, %v", tc.family, tc.code, got, ok, tc.want, tc.ok)
		}
	}
}

// TestOfficeLine gives the metrics Office measures a line of a symbol font by,
// in any spelling of the family, and none for another family.
func TestOfficeLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family          string
		ascent, descent float32
		ok              bool
	}{
		{"Symbol", 1.005, 0.22, true},
		{" wingdings ", 0.899, 0.211, true},
		{"Wingdings 2", 0.843, 0.211, true},
		{"wingdings3", 0.928, 0.211, true},
		{"Webdings", 0.8, 0.2, true},
		{"Times New Roman", 0, 0, false},
	} {
		if a, d, ok := OfficeLine(tc.family); a != tc.ascent || d != tc.descent || ok != tc.ok {
			t.Errorf("%q: %v %v %v, want %v %v %v", tc.family, a, d, ok, tc.ascent, tc.descent, tc.ok)
		}
	}
}

func TestOfficeGlyph(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		family string
		code   rune
		want   Glyph
		ok     bool
	}{
		{"Wingdings 2", 0xF097, Glyph{Left: 0.084, Bottom: 0.168, Right: 0.470, Top: 0.554}, true},
		{" wingdings2 ", 0x96, Glyph{Draw: 0xe467, Left: 0.084, Bottom: 0.265, Right: 0.277, Top: 0.458}, true},
		{"Wingdings", 0x6C, Glyph{}, false},
		{"Arial", 0x97, Glyph{}, false},
	} {
		if got, ok := OfficeGlyph(tc.family, tc.code); got != tc.want || ok != tc.ok {
			t.Errorf("OfficeGlyph(%q, %#x) = %v, %v; want %v, %v", tc.family, tc.code, got, ok, tc.want, tc.ok)
		}
	}
}
