package pdf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// withEntries returns the zip pkg with n empty entries added after its
// own, each a file the document never reads.
func withEntries(t *testing.T, pkg []byte, n int) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("Unused/%d", i), Method: zip.Store}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestConvert_PackagesOfManyEntries converts packages of 20,000 entries and
// one of 70,000, more than the 65,536 an OpenDocument package may hold; an
// OOXML package's entries are held to the memory budget, whose refusal names
// the field that raises it.
func TestConvert_PackagesOfManyEntries(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	dir := convertFontDir(t)
	for _, tc := range []struct {
		format testFormat
		pkg    []byte
		capped bool
	}{
		{formatODT, targetODT(t), true},
		{formatDOCX, testDOCX(t), false},
	} {
		_, err := fromFormat(tc.format, bytes.NewReader(withEntries(t, tc.pkg, 20_000)), WithConvertFontDirs(dir)).WriteTo(context.Background(), io.Discard)
		if err != nil {
			t.Errorf("%s of 20,000 entries: %v, want a PDF", tc.format, err)
		}
		many := withEntries(t, tc.pkg, 70_000)
		_, err = fromFormat(tc.format, bytes.NewReader(many), WithConvertFontDirs(dir)).WriteTo(context.Background(), io.Discard)
		if tc.capped {
			if !errors.Is(err, ErrConvertInputTooLarge) || errors.Is(err, ErrConvertMemoryBudget) {
				t.Errorf("%s of 70,000 entries: %v, want ErrConvertInputTooLarge alone", tc.format, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s of 70,000 entries: %v, want a PDF", tc.format, err)
		}
		_, err = fromFormat(tc.format, bytes.NewReader(many), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 16 << 20})).WriteTo(context.Background(), io.Discard)
		var limit *LimitError
		if !errors.As(err, &limit) || limit.Field != "MaxConvertMemoryBytes" {
			t.Errorf("%s of 70,000 entries past its budget: %v, want MaxConvertMemoryBytes named", tc.format, err)
		}
	}
}
