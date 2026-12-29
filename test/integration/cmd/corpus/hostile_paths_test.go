package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPathStressDocs builds the path probes, which must stay small, and renders
// the one that costs least.
func TestPathStressDocs(t *testing.T) {
	t.Parallel()

	for _, d := range pathStressDocs() {
		dir := t.TempDir()
		if err := d.write(dir); err != nil {
			t.Fatalf("%s: %v", d.name, err)
		}
		info, err := os.Stat(filepath.Join(dir, d.file))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 4<<10 {
			t.Errorf("%s takes %d bytes, want at most 4 KiB", d.name, info.Size())
		}
		if d.name != "pdf-path-tiny-dashes" {
			continue
		}
		if got := convertOne(t.Context(), dir, nil, textChecks{}, nil); got.Result != "drawn" || got.Pages != 1 {
			t.Errorf("%s ended %+v, want one page drawn", d.name, got)
		}
	}
}
