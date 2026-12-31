package dct

import (
	"bytes"
	"context"
	"errors"
	"math"
)

// endOfImage is the marker a JPEG ends with (T.81, B.2.1).
var endOfImage = []byte{0xFF, 0xD9}

// EndsEarly reports whether the JPEG data ends before its image does, so that
// what reads it draws a part. Data with an end-of-image marker past the header
// of its first scan does not: an encoder writes it last, and the coded data
// escapes its bytes (T.81, B.1.1.5), where the thumbnail of an application
// segment ahead of the scan holds one of its own. No scan is read to find it,
// so data damaged before it is not reported.
//
// Without the marker, a progressive image lacks scans, as [DecodeChecked]
// takes it, and the scans of a sequential one are read, their blocks counted
// and not kept: an image that lacks the marker alone is whole. Data that breaks
// off ahead of its first scan ends early; a coding this package lacks is not
// reported. It fails with the context's error alone.
func EndsEarly(ctx context.Context, data []byte) (bool, error) {
	d := &decoder{data: data, maxSamples: math.MaxInt64, checkOnly: true, countOnly: true}
	err := d.decodeImage(ctx)
	if err == nil {
		if bytes.LastIndex(data[d.firstScanData:], endOfImage) >= 0 {
			return false, nil
		}
		if d.progressive {
			return true, nil
		}
		d = &decoder{data: data, maxSamples: math.MaxInt64, countOnly: true}
		err = d.decodeImage(ctx)
	}
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.Is(err, ErrMalformed):
		return true, nil
	case err != nil:
		return false, nil //nolint:nilerr // a coding this package lacks says nothing of the data
	}
	return d.partial, nil
}
