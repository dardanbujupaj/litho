package writer

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestReduceImagesFailsOnAnImageItCannotSerialize locks what becomes of an
// image whose dictionary holds a name no file can: the pass fails with the
// serializer's error, as the write would, and never replaces the image with
// an empty stream.
func TestReduceImagesFailsOnAnImageItCannotSerialize(t *testing.T) {
	t.Parallel()
	const w, h = 64, 64
	alloc := NewObjAllocator(0)
	ref := alloc.Alloc(ast.NewStream(imageDict(w, h, ast.PdfDict{"Private": ast.PdfName("a\x00b")}), gradientRGB(w, h)))
	_, err := ReduceImages(context.Background(), alloc, nil, ImageReduction{Quality: 60})
	if !errors.Is(err, ErrNameHoldsNull) {
		t.Errorf("ReduceImages: %v, want ErrNameHoldsNull", err)
	}
	if s := streamAt(t, alloc, ref.ObjectNum); s.Dict["Width"] != ast.PdfInt(w) {
		t.Errorf("the image became a stream with dictionary %v", s.Dict)
	}
}
