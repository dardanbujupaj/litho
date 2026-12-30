package office

import (
	"archive/zip"
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestCheckParsedBytes_CountsSizesThatWrap checks that parts whose stated
// sizes add up past 64 bits are refused.
func TestCheckParsedBytes_CountsSizesThatWrap(t *testing.T) {
	files := []*zip.File{
		{FileHeader: zip.FileHeader{Name: "a.xml", CompressedSize64: 10}},
		{FileHeader: zip.FileHeader{Name: "b.xml", CompressedSize64: math.MaxUint64 - 5}},
	}
	if err := CheckParsedBytes(files, 100); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("error %v, want the parts refused", err)
	}
}
