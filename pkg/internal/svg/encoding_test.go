package svg

import (
	"strings"
	"testing"
)

// TestParse_DeclaredUTF16 locks that a file in UTF-8 whose XML declaration
// names UTF-16 is read in UTF-8.
func TestParse_DeclaredUTF16(t *testing.T) {
	for _, name := range []string{"utf-16", "UTF-16LE", "utf-16be"} {
		src := `<?xml version="1.0" encoding="` + name + `"?><svg width="40" height="10"><title>é</title></svg>`
		d := parse(t, src)
		if got := collapsedTitle(d); d.Size().Width != 30 || got != "é" {
			t.Errorf("%s: width %v and title %q, want 30 points and é", name, d.Size().Width, got)
		}
	}
}

// collapsedTitle returns the text of the title of d.
func collapsedTitle(d *Document) string {
	return strings.TrimSpace(d.root.FirstChild.FirstChild.Data)
}
