package cmap

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrCMapTooLarge reports a CMap program past its parse budget: ranges that
// expand to more codes than [maxCMapRangeCodes], more codespace ranges than
// [maxCodeSpaceRanges] or more notdef entries than [maxNotdefEntries], each
// scaled with the stream budget. It wraps [limits.ErrStreamTooLarge].
var ErrCMapTooLarge = fmt.Errorf("CMap exceeds its parse budget: %w", limits.ErrStreamTooLarge)
