package jbig2

import "testing"

// TestNominalTemplates gathers the SLTP context of Figures 8 to 11 over the
// lengthened rows of each template: they must hold every fixed and adaptive
// pixel once, and give the context the table states.
func TestNominalTemplates(t *testing.T) {
	t.Parallel()

	for template, nominal := range nominalTemplates {
		pixels := make(map[[2]int]uint32)
		i := 0
		for _, run := range genericTemplates[template] {
			for x := run.x0; x <= run.x1; x++ {
				pixels[[2]int{x, run.dy}] = sltpPixels[template].fixed[i]
				i++
			}
		}
		for a, v := range sltpPixels[template].at {
			pixels[nominal.at[a]] = v
		}
		var got uint32
		n := 0
		for _, run := range nominal.runs {
			for x := run.x0; x <= run.x1; x++ {
				v, ok := pixels[[2]int{x, run.dy}]
				if !ok {
					t.Errorf("template %d: (%d,%d) is no pixel of the template", template, x, run.dy)
				}
				got = got<<1 | v
				n++
			}
		}
		if n != len(pixels) || 1<<n != genericContexts(template) {
			t.Errorf("template %d: %d pixels in the rows, want %d", template, n, len(pixels))
		}
		if got != nominal.sltp {
			t.Errorf("template %d: SLTP context %#x, want %#x", template, nominal.sltp, got)
		}
	}
}
