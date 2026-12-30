package icc

import "errors"

// Sentinel errors for ICC profile failures.
var (
	// ErrMalformed indicates a profile that breaks ICC.1, or that lacks data a
	// conversion reads.
	ErrMalformed = errors.New("malformed ICC profile")

	// ErrUnsupported indicates a profile construct this package does not
	// transform.
	ErrUnsupported = errors.New("unsupported ICC profile construct")

	// ErrLimit indicates a profile that exceeds one of this package's
	// anti-DoS limits.
	ErrLimit = errors.New("ICC profile exceeds a decoding limit")
)
