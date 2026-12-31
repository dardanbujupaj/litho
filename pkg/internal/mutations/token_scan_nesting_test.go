package mutations

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestScanOutputForTokens_ReadsNestingToItsEnd pins that a copy of a removed
// word is found however deep it lies in the arrays, dictionaries and references
// of the file, on a stack that stays small, and that an object nested deeper
// than the parser reads is reported unread with the reason.
func TestScanOutputForTokens_ReadsNestingToItsEnd(t *testing.T) {
	const word = "SECRET"
	nest := func(levels int, of string) string {
		return strings.Repeat("[ ", levels) + of + strings.Repeat(" ]", levels)
	}
	const leaf = "<534543524554>"
	content := func(data string) string {
		return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(data), data)
	}
	// Links that each nest a reference to the next as deep as one object may.
	const links, levels = 150, 5000
	chain := func(first, levels int) []string {
		var objs []string
		for i := 1; i < links; i++ {
			objs = append(objs, nest(levels, fmt.Sprintf("%d 0 R", first+i)))
		}
		return append(objs, leaf)
	}
	for _, tt := range []struct {
		name, catalog, contents, trailer string
		objs                             []string
		unread                           bool
	}{
		{name: "one object", catalog: "/PieceInfo " + nest(levels, leaf)},
		{name: "a content operand", contents: "/P << /ActualText " + nest(levels, leaf) + " >> BDC EMC"},
		{name: "references", catalog: "/PieceInfo 5 0 R", objs: chain(5, levels)},
		{name: "the file identifier", trailer: "/ID [5 0 R 5 0 R]", objs: chain(5, levels)},
		{name: "a long chain from the file identifier", trailer: "/ID [5 0 R 5 0 R]", objs: chain(5, 0)},
		{name: "past the parser", catalog: "/PieceInfo 5 0 R", objs: []string{nest(20_000, leaf)}, unread: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := rawPDF(append([]string{
				"<< /Type /Catalog /Pages 2 0 R " + tt.catalog + " >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
				content(tt.contents),
			}, tt.objs...))
			data = []byte(strings.Replace(string(data), "/Root 1 0 R", "/Root 1 0 R "+tt.trailer, 1))
			doc, alloc := newMutationDoc(t, data)
			atAnyDepth(t, func(ctx context.Context) {
				scan, err := ScanOutputForTokens(ctx, alloc, doc, []string{word})
				if err != nil {
					t.Fatal(err)
				}
				if got := len(scan.Unreadable) > 0; got != tt.unread || got != (scan.Reason != nil) {
					t.Errorf("unread %v for %v, want any: %v", scan.Unreadable, scan.Reason, tt.unread)
				}
				if (len(scan.Hits) == 0) != tt.unread {
					t.Errorf("hits %v", scan.Hits)
				}
			})
		})
	}
}
