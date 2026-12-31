package odf

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestAdjusted_Unread checks that a picture that does not decode keeps its
// colors and is told of once.
func TestAdjusted_Unread(t *testing.T) {
	t.Parallel()
	pic := &layout.Picture{Width: 2, Height: 2, Source: &typeset.ImageSource{Width: 2, Height: 2, JPEG: []byte("no picture")}}
	var memo Adjusted
	if got := AdjustPicture(context.Background(), &memo, pic, Props{attrs: map[string]string{"draw:color-mode": "greyscale"}}); got != pic {
		t.Errorf("picture %+v, want the document's", got)
	}
	if msg := memo.Unread(); msg != effect.RecolorsUnread {
		t.Errorf("warning %q, want %q", msg, effect.RecolorsUnread)
	}
	if msg := memo.Unread(); msg != "" {
		t.Errorf("warning %q again", msg)
	}
}
