package formula

import (
	"testing"

	mt "github.com/gotenberg/litho/pkg/internal/typography/mathtable"
)

// TestAssemble_WarnsWhereItStops warns of an assembly cut to its most glyphs,
// one of a lone extender among them, and of none that covers its target.
func TestAssemble_WarnsWhereItStops(t *testing.T) {
	s := dejavu(t)
	st := mathStyle("DejaVu Math TeX Gyre", 10)
	extender := mt.Part{GID: 1, FullAdvance: 1000, StartConnector: 100, EndConnector: 100, Extender: true}
	end := mt.Part{GID: 2, FullAdvance: 1000, StartConnector: 100, EndConnector: 100}
	for name, parts := range map[string][]mt.Part{"a lone extender": {extender}, "an end and an extender": {end, extender}} {
		for _, reach := range []float64{0.5, 2} {
			l := newLayouter(t.Context(), s)
			f := l.faceOf(&st)
			full := f.units(1000, st.Size)
			g := l.assemble(f, &mt.Assembly{Parts: parts}, true, float64(full*MaxAssemblyGlyphs)*reach, st.Size)
			if g == nil || len(g.parts) > MaxAssemblyGlyphs {
				t.Fatalf("%s: no assembly of at most %d glyphs", name, MaxAssemblyGlyphs)
			}
			if warned := len(l.warnings) == 1; warned != (reach > 1) {
				t.Errorf("%s asked for %g times its most glyphs: warnings %v", name, reach, l.warnings)
			}
		}
	}
}
