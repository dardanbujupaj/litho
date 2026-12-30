package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestBlipPicture_UnreadPictureIsWarned checks that a picture whose effects
// are left out because it does not decode says so.
func TestBlipPicture_UnreadPictureIsWarned(t *testing.T) {
	t.Parallel()
	blip, err := ooxml.Parse(t.Context(), []byte(`<a:blip xmlns:a="`+ooxml.NSA+`"><a:grayscl/></a:blip>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 2, Height: 2, Source: &typeset.ImageSource{Width: 2, Height: 2, JPEG: []byte("no picture")}}
	r := &reader{ctx: t.Context(), warned: map[string]bool{}}
	if got := r.recolor(&fillCtx{}, pic, blip); got != pic {
		t.Errorf("picture %+v, want the document's", got)
	}
	if len(r.warnings) != 1 || r.warnings[0].Code != warn.PictureUnreadable || r.warnings[0].Effect != warn.Approximated {
		t.Errorf("warnings %+v, want one of the picture", r.warnings)
	}
}
