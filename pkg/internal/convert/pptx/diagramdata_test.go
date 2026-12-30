package pptx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestDiagram_WithoutData checks that a SmartArt frame whose data part is
// missing says that it is left out.
func TestDiagram_WithoutData(t *testing.T) {
	t.Parallel()
	d := diagramDeck("")
	delete(d.parts, "ppt/diagrams/data1.xml")
	doc, warnings := readDeck(t, d)
	if n := len(doc.Slides[0].Shapes); n != 0 {
		t.Errorf("%d shapes, want none", n)
	}
	if len(warnings) != 1 || warnings[0].Effect != warn.Omitted || !strings.Contains(warnings[0].Message, "SmartArt") {
		t.Errorf("warnings %+v, want the diagram's", warnings)
	}
}
