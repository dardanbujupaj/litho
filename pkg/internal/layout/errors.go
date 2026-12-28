package layout

import "errors"

// ErrInvalidOptions reports a nil root or font index, or a page box whose
// size or margins are not finite, or leave no positive page area.
var ErrInvalidOptions = errors.New("invalid layout options")
