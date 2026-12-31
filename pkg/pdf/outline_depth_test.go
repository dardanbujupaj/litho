package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// bookmarkDepth returns how many levels bookmarks nest along their first items.
func bookmarkDepth(bookmarks []models.Bookmark) int {
	depth := 0
	for ; len(bookmarks) > 0; bookmarks = bookmarks[0].Children {
		depth++
	}
	return depth
}

// TestOutline_DeepestRead pins that an outline nested to
// [document.MaxTreeDepth] is listed, split, merged and set whole, and that
// none of them comes near the stack that ends the process.
func TestOutline_DeepestRead(t *testing.T) {
	const depth = document.MaxTreeDepth + 1 // The first level is at depth 0.
	ctx := context.Background()
	data := prunePDF(depth, 0, 0)
	r := openBytes(t, data)

	for _, tt := range []struct {
		name  string
		write func(out *bytes.Buffer) error
	}{
		{"read", func(out *bytes.Buffer) error { out.Write(data); return nil }},
		{"split", func(out *bytes.Buffer) error { return Split(ctx, r, []int{1}, out) }},
		{"merge", func(out *bytes.Buffer) error { return Merge(ctx, []*Reader{r, r}, out) }},
		{"set", func(out *bytes.Buffer) error {
			bookmarks, err := r.Bookmarks(ctx)
			if err != nil {
				return err
			}
			for level := bookmarks; len(level) > 0; level = level[0].Children {
				level[0].PageNumber = 1
			}
			w := NewWriter(r)
			w.SetBookmarks(bookmarks)
			return w.WriteTo(ctx, out)
		}},
	} {
		testlimit.Stack(t, 64<<20, func() {
			var out bytes.Buffer
			if err := tt.write(&out); err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			bookmarks, err := openBytes(t, out.Bytes()).Bookmarks(ctx)
			if err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			if got := bookmarkDepth(bookmarks); got != depth {
				t.Errorf("%s: %d levels, want %d", tt.name, got, depth)
			}
		})
	}
}

// TestOutline_TooDeep pins that an outline nested past
// [document.MaxTreeDepth] fails what would otherwise lose the items below it.
func TestOutline_TooDeep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := openBytes(t, prunePDF(document.MaxTreeDepth+2, 0, 0))

	_, listed := r.Bookmarks(ctx)
	for name, err := range map[string]error{
		"list":  listed,
		"split": Split(ctx, r, []int{1}, &bytes.Buffer{}),
		"merge": Merge(ctx, []*Reader{r, r}, &bytes.Buffer{}),
	} {
		if !errors.Is(err, ErrMalformedPDF) || !document.IsTreeTooDeep(err) {
			t.Errorf("%s: %v, want the outline refused", name, err)
		}
	}
}
