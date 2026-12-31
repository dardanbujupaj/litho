package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestBullet_LargerThanTheCap checks that a bullet of a size past the cap is
// drawn at the cap, with a warning, not at the text's size.
func TestBullet_LargerThanTheCap(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		bullet   Bullet
		size     float64
		warnings int
	}{
		"scale":  {Bullet{Scale: 6}, 80, 1},
		"points": {Bullet{Points: 5000}, 1440, 1},
		"fits":   {Bullet{Scale: 4}, 80, 0},
	} {
		bu := tc.bullet
		bu.Kind, bu.Char = BulletChar, "*"
		p := para("x", RunStyle{Families: []string{"Built Sans"}, Size: 20})
		p.Bullet, p.MarginLeft, p.Indent = &bu, 40, -40
		doc := deck(&Slide{Shapes: []*Shape{box(0, 0, 900, 500, p)}})
		out := convertBuilt(t, doc, office.Options{})
		if got := runOf(out.Pages[0].Content, "*"); got == nil || !near(got.Size, tc.size, 0.01) {
			t.Errorf("%s: bullet %+v, want it at %v points", name, got, tc.size)
		}
		n := 0
		for _, w := range out.Warnings {
			if w.Code == warn.LimitReached {
				n++
			}
		}
		if n != tc.warnings {
			t.Errorf("%s: warnings %+v, want %d", name, out.Warnings, tc.warnings)
		}
	}
}
