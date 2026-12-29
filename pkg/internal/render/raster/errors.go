package raster

import "errors"

var (
	// ErrInvalidPath reports a coordinate that is not finite, an unknown path
	// operation or one missing its points, an unknown fill rule, or a
	// flattening tolerance that is not positive and finite.
	ErrInvalidPath = errors.New("invalid path")

	// ErrTooComplex reports a path that flattens to more segments than the
	// rasterizer accepts in one call.
	ErrTooComplex = errors.New("path too complex")

	// ErrSizeMismatch reports a raster width or height that is not positive or
	// is above [math.MaxInt32], or a clip mask whose size differs from the
	// raster it is used with.
	ErrSizeMismatch = errors.New("raster size mismatch")
)
