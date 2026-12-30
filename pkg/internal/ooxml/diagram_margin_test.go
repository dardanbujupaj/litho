package ooxml

import "testing"

// TestDiagramTextSizeMarginOfAMarginOfAMargin states margins that refer to one
// another in a chain, tMarg to lMarg and rMarg to tMarg: each takes the margin
// at the end of the chain, whichever is read first.
func TestDiagramTextSizeMarginOfAMarginOfAMargin(t *testing.T) {
	node := `<dgm:constrLst><dgm:constr type="lMarg" refType="primFontSz" fact="0.5"/><dgm:constr type="tMarg" refType="lMarg"/>` +
		`<dgm:constr type="rMarg" refType="tMarg"/><dgm:constr type="bMarg" refType="rMarg"/></dgm:constrLst>`
	for range 20 {
		got := sizedNodes(t, []string{"a"}, `<dgm:constrLst><dgm:constr type="primFontSz" for="ch" forName="node" val="20"/></dgm:constrLst>`, node)[0].Insets
		if want := [4]int64{127000, 127000, 127000, 127000}; got != want {
			t.Fatalf("insets %v, want half of 20 points on every side, %v", got, want)
		}
	}
}
