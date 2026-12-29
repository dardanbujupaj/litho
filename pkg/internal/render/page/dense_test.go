package page

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// denseBand is a path of n segments up and down between y = 30 and y = 70 of a
// page of 100 by 100, from x = 10 to x = 90 and back as often as it takes: closed,
// it encloses the band but for slivers.
func denseBand(n int) string {
	var b strings.Builder
	b.WriteString("10 30 m\n")
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "%d.%d %d l\n", 10+i%800/10, i%10, 30+i%2*40)
	}
	return b.String()
}

// TestRenderDrawsDensePaths draws paths of more segments than are held at once,
// each beside one of a few that shows the same.
func TestRenderDrawsDensePaths(t *testing.T) {
	t.Parallel()
	band := denseBand(9 << 17)
	for name, content := range map[string]string{
		"fill":          band + "h f",
		"stroke":        denseBand(1<<18) + "S",
		"dashed stroke": "[1 .5] 0 d " + denseBand(1<<16) + "S",
		"tiny dashes":   "[.00004 .00001] 0 d 40 w 10 50 m 90 50 l S",
		"clip":          band + "h W n 0 0 100 100 re f",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, report := draw(t, fixture{content: content})
			if len(report.Unsupported) > 0 {
				t.Errorf("left out: %v, want nothing", report.Unsupported)
			}
			for _, x := range []int{5, 95} {
				if got := at(t, img, x, 50); got != paper {
					t.Errorf("pixel (%d,50) = %v, want paper", x, got)
				}
			}
			for _, y := range []int{25, 75} {
				if got := at(t, img, 50, y); got != paper {
					t.Errorf("pixel (50,%d) = %v, want paper", y, got)
				}
			}
			ink := 0
			for x := 15; x < 85; x++ {
				for y := 35; y < 65; y++ {
					ink += 255 - int(at(t, img, x, y).r)
				}
			}
			if share := float64(ink) / (70 * 30 * 255); share < 0.45 {
				t.Errorf("%.0f%% of the band is ink, want half or more", share*100)
			}
		})
	}
}

// countdown is a context done after its Err was read left times.
type countdown struct {
	context.Context
	left int
}

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// TestRenderStopsInADensePath cancels a render while its one path is drawn: no
// path is passed over for it.
func TestRenderStopsInADensePath(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"S", "h W n 0 0 100 100 re f"} {
		doc, pg := open(t, fixture{content: denseBand(1<<18) + op}.bytes(), models.Limits{})
		ctx := &countdown{Context: context.Background(), left: 1 << 30}
		if _, _, err := Render(ctx, doc, pg, fixture{}.options()); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		// Close to the end the scan is at work, or close to it.
		looks := 1<<30 - ctx.left
		ctx = &countdown{Context: context.Background(), left: looks * 9 / 10}
		if _, _, err := Render(ctx, doc, pg, fixture{}.options()); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: err = %v after %d of %d looks at the context, want context.Canceled", op, err, looks*9/10, looks)
		}
	}
}
