package omml

import "testing"

// TestStyledEveryVariant styles a letter of each table in every variant: a
// variant without a form of it leaves the letter as it is.
func TestStyledEveryVariant(t *testing.T) {
	t.Parallel()
	for v := normal; v <= monospace; v++ {
		for _, r := range []rune{'A', 'z', '0', 'α', '∇', '+'} {
			if got := styled(r, v); got == 0 {
				t.Errorf("variant %d leaves %q out", v, r)
			}
		}
	}
	const run = `<m:r><m:rPr><m:scr m:val="monospace"/></m:rPr><m:t>α</m:t></m:r>`
	if got := read(t, run).AltText(); got != "α" {
		t.Errorf("a monospace alpha reads %q", got)
	}
}
