package page

import "testing"

// TestClipClosedMidway clips to a subpath that goes on after its h, from the
// point the h returns to (ISO 32000-1, 8.5.2.1): two lines from a corner of the
// page, whose fill is the triangle they and the way back make.
func TestClipClosedMidway(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]string{
		"after a line":  "0 0 m 100 0 l h 100 100 l 0 100 l",
		"after a point": "0 0 m h 100 0 l 100 100 l 0 100 l",
		"after two":     "0 0 m 0 0 l 0 0 l h 100 100 l 0 100 l",
	} {
		img, report := draw(t, fixture{content: path + " W n 1 0 0 rg 0 0 100 100 re f"})
		if report.Unsupported[Skipped] != 0 {
			t.Errorf("%s: %v", name, report.Unsupported)
		}
		expect(t, img, 0, map[[2]int]rgb{{20, 40}: red})
	}
}
