package surface

import "errors"

// ErrTooLarge reports a surface a constructor refuses: a side that is not
// positive, more pixels than the budget the caller passed, or a [Plane]
// channel count outside 1 to [MaxPlaneChannels].
var ErrTooLarge = errors.New("surface size out of bounds")
