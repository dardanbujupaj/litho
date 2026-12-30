package jbig2

import (
	"errors"
	"fmt"
)

// Sentinel errors for JBIG2 decoding failures.
var (
	// ErrMalformed indicates data that breaks the syntax of ITU-T T.88.
	ErrMalformed = errors.New("malformed JBIG2 data")

	// ErrUnsupported indicates an extension segment flagged necessary (T.88,
	// 7.4.14), which this decoder does not implement.
	ErrUnsupported = errors.New("unsupported JBIG2 construct")

	// ErrLimit indicates data that exceeds one of this package's anti-DoS
	// limits.
	ErrLimit = errors.New("JBIG2 data exceeds a decoding limit")

	// ErrTooLarge indicates data past what the caller's cap admits: a bitmap of
	// more bytes, be it the page, a region, or one that a region or a dictionary
	// is built from, or bitmaps, symbols and instances that together take more
	// than maxDecodedAreas or maxCodedPixels times it. A larger cap decodes it.
	// It wraps [ErrLimit].
	ErrTooLarge = fmt.Errorf("%w: too large", ErrLimit)
)
