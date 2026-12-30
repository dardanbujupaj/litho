package slides

import (
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestText_ManySymbolBullets checks that every bullet of a symbol font reads
// as the character it shows, however many different ones a body has.
func TestText_ManySymbolBullets(t *testing.T) {
	t.Parallel()
	const n = 1100
	ps := make([]Paragraph, n)
	for i := range ps {
		ps[i] = para("a", arial(1))
		ps[i].Bullet = &Bullet{Kind: BulletChar, Char: "\uf070", Families: []string{"Wingdings 3", "Face " + strconv.Itoa(i)}}
	}
	out := convertBuilt(t, deck(&Slide{Shapes: []*Shape{box(0, 0, 300, 300, ps...)}}), office.Options{})
	read := 0
	var walk func(*typeset.StructElem)
	walk = func(e *typeset.StructElem) {
		if e.Role == "Lbl" && e.ActualText == "•" {
			read++
		}
		for _, k := range e.Kids {
			walk(k)
		}
	}
	walk(out.Structure)
	if read != n {
		t.Errorf("%d bullets of %d read as the character they show", read, n)
	}
}
