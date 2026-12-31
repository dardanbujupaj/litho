package ooxml

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestBlipMemo_Unread checks that a picture that does not decode keeps its
// colors and is told of once.
func TestBlipMemo_Unread(t *testing.T) {
	t.Parallel()
	blip, err := Parse(context.Background(), []byte(`<a:blip xmlns:a="`+NSA+`"><a:grayscl/></a:blip>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 2, Height: 2, Source: &typeset.ImageSource{Width: 2, Height: 2, JPEG: []byte("no picture")}}
	var memo BlipMemo
	if msg := memo.Unread(); msg != "" {
		t.Errorf("warning %q before any picture", msg)
	}
	if got := BlipTones(context.Background(), &memo, pic, blip, nil, true); got != pic {
		t.Errorf("picture %+v, want the document's", got)
	}
	if msg := memo.Unread(); msg != effect.RecolorsUnread {
		t.Errorf("warning %q, want %q", msg, effect.RecolorsUnread)
	}
	if msg := memo.Unread(); msg != "" {
		t.Errorf("warning %q again", msg)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var stopped BlipMemo
	BlipTones(ended, &stopped, pic, blip, nil, true)
	if msg := stopped.Unread(); msg != "" {
		t.Errorf("warning %q of a conversion that ended", msg)
	}
}
