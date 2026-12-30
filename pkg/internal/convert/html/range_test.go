package html

import (
	"testing"

	dom "golang.org/x/net/html"
)

// TestRangeValue_Steps locks where the thumb of a range input lands on its
// steps, and that a step too small beside the value to move it ends too.
func TestRangeValue_Steps(t *testing.T) {
	for _, tt := range []struct {
		min, max, value, step string
		want                  float64
	}{
		{"0", "10", "4", "5", 0.5},
		{"0", "10", "9", "4", 0.8},
		{"0", "9", "9", "5", 5.0 / 9},
		{"0", "1e10", "1e10", "1e-300", 1},
		{"-1e300", "1e300", "1e300", "7", 1},
	} {
		n := &dom.Node{Type: dom.ElementNode, Data: "input", Attr: []dom.Attribute{
			{Key: "min", Val: tt.min}, {Key: "max", Val: tt.max}, {Key: "value", Val: tt.value}, {Key: "step", Val: tt.step},
		}}
		if got := rangeValue(n); got != tt.want {
			t.Errorf("min %s, max %s, value %s, step %s: %v, want %v", tt.min, tt.max, tt.value, tt.step, got, tt.want)
		}
	}
}
