package dct

import "errors"

// Sentinel errors for JPEG decoding and encoding failures.
var (
	// ErrMalformed indicates data that breaks the syntax of ITU-T T.81.
	ErrMalformed = errors.New("malformed JPEG data")

	// ErrUnsupported indicates a coding this decoder does not implement:
	// lossless, arithmetic or hierarchical coding, a second frame, samples
	// other than 8 bits, or a component count other than 1, 3 or 4.
	ErrUnsupported = errors.New("unsupported JPEG coding")

	// ErrLimit indicates a frame past one of this package's anti-DoS limits:
	// more samples than the sample cap, or for [DecodeDC] more blocks; more
	// blocks than its data holds bits, for [DecodeDC] and [NewRowDecoder];
	// or more coefficients than an int counts.
	ErrLimit = errors.New("JPEG data exceeds a decoding limit")

	// ErrRowOrder indicates a coding [Decode] reads that does not code the
	// rows of the image in order, which a [RowDecoder] needs.
	ErrRowOrder = errors.New("JPEG data does not code its rows in order")

	// ErrPartial comes with the samples of an image that lacks part of its
	// coded data: damaged data, data that ends early, restart intervals
	// missing, or a component no scan codes. The blocks that data would have
	// given keep what the other scans gave them, and are mid-grey when none
	// did.
	ErrPartial = errors.New("JPEG image decoded without part of its data")

	// ErrInvalidInput indicates samples or options [Encode] cannot write:
	// a component count other than 1, 3 or 4, dimensions outside the frame
	// header's range, samples whose length does not match the image, an
	// option out of range, or, where int is 32 bits, an image whose padded
	// blocks hold more coefficients of one component than an int counts.
	ErrInvalidInput = errors.New("invalid JPEG encoder input")
)
