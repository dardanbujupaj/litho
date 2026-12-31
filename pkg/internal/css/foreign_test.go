package css

import "testing"

func TestParseColor_Exported(t *testing.T) {
	tests := []struct {
		s       string
		c       Color
		current bool
		ok      bool
	}{
		{"red", Color{R: 1, A: 1}, false, true},
		{" #00f ", Color{B: 1, A: 1}, false, true},
		{"rgba(0, 255, 0, 0.5)", Color{G: 1, A: 0.5}, false, true},
		{"currentColor", Color{}, true, true},
		{"transparent", Color{}, false, true},
		{"red blue", Color{}, false, false},
		{"nonsense", Color{}, false, false},
	}
	for _, tt := range tests {
		c, cur, ok := ParseColor(tt.s)
		if c != tt.c || cur != tt.current || ok != tt.ok {
			t.Errorf("ParseColor(%q) = %v, %v, %v; want %v, %v, %v", tt.s, c, cur, ok, tt.c, tt.current, tt.ok)
		}
	}
}
