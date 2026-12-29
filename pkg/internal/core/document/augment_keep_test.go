package document

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// cancelAtScanEndReader is a [scanCountingReader] that cancels a context once
// the raw-byte scan has read the end of the file.
type cancelAtScanEndReader struct {
	scanCountingReader
	cancel context.CancelFunc
}

func (c *cancelAtScanEndReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.scanCountingReader.ReadAt(p, off)
	if c.completed.Load() > 0 {
		c.cancel()
	}
	return n, err
}

// TestAugmentXRef_KeepsAFinishedScan pins that a cancellation that comes once
// the scan has read the whole file, before the index takes what it found, does
// not make the next run read the file again: the run it ends leaves the index
// as it stood, and the next one adds what the first found.
func TestAugmentXRef_KeepsAFinishedScan(t *testing.T) {
	t.Parallel()

	const unlisted = 4
	data := unlistedObjectsPDF(unlisted, 300<<10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &cancelAtScanEndReader{scanCountingReader: scanCountingReader{r: bytes.NewReader(data)}, cancel: cancel}
	doc := openUnlistedObjects(t, src, int64(len(data)))

	if err := doc.AugmentXRef(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("AugmentXRef cancelled at the end of the scan returned %v, want the cancellation", err)
	}
	if doc.XRefAugmented() {
		t.Fatal("the cancelled run reports the index augmented")
	}
	const want = 3 + unlisted
	if got := doc.HighestObjectNumber(context.Background()); got != want {
		t.Errorf("after a cancelled run: HighestObjectNumber = %d, want %d", got, want)
	}
	if got := src.completed.Load(); got != 1 {
		t.Errorf("the scan read the whole file %d times, want once", got)
	}
}
