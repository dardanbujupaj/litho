package css

import "testing"

// TestVars_CyclesAreInvalid checks that every custom property of a cycle is
// invalid at computed-value time, whatever the fallback of the reference that
// closes it, that a property outside the cycle takes its own fallback, and that
// a fallback nothing uses closes no cycle (CSS Variables 1, 2.3).
func TestVars_CyclesAreInvalid(t *testing.T) {
	t.Parallel()
	for decls, want := range map[string]float64{
		"--a: var(--a, 10px); margin-top: var(--a, 20px)":                                          15,
		"--a: var(--b, 10px); --b: var(--a, 12px); margin-top: var(--a, 20px)":                     15,
		"--a: var(--b, 10px); --b: var(--a, 12px); margin-top: var(--b, 20px)":                     15,
		"--a: var(--b, 10px); --b: var(--a, 12px); --c: var(--a, 24px); margin-top: var(--c)":      18,
		"--c: var(--a, 24px); --a: var(--b, 10px); --b: var(--a, 12px); margin-top: var(--c)":      18,
		"--a: var(--b, 10px); --b: 4px; margin-top: var(--a, 20px)":                                3,
		"--a: var(--b, 10px); margin-top: var(--a, 20px)":                                          7.5,
		"--a: var(--b, var(--a)); --b: 4px; margin-top: var(--a, 20px)":                            3,
		"--x: 8px; --a: var(--b, 1px) var(--x); --b: calc(var(--a, 1px)); margin-top: var(--b, 0)": 0,
	} {
		c := compute(t, "<p id=t>a", "p{margin-top:1px;"+decls+"}")
		if got := c.of("t").Margin[Top].Value; !near(got, want) {
			t.Errorf("%s: margin-top %vpt, want %v", decls, got, want)
		}
	}
}
