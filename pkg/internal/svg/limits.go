package svg

import "github.com/gotenberg/litho/pkg/internal/limits"

// maxDepth is the deepest level the walks of a drawing's elements follow:
// [limits.MaxWalkDepth], which says why. The renderer, which walks the
// elements a use element instantiates too, fails past
// [models.Limits.MaxConvertDepth] of them.
const maxDepth = limits.MaxWalkDepth

// maxGroupNesting caps the groups for opacity and clipping nested in one
// rendering: deeper ones paint their content without the group, with a
// warning. The
// typeset model bounds group nesting at 24 for the whole page, which
// the HTML layout's own groups share. Anti-DoS guard, not spec-mandated:
// drawings rarely nest translucent groups more than twice.
const maxGroupNesting = 3

// maxCoordinate bounds every coordinate and length the renderer reads, in
// user units: a larger magnitude is clamped. Overflow guard, not
// spec-mandated: sums and products of such values stay finite, and 2^24
// pixels is far beyond any page.
const maxCoordinate = 1 << 24

// maxDrawCache caps the renderings a [Document] keeps, one per viewport
// size its content depends on. Anti-DoS guard, not spec-mandated: a
// picture is drawn at a handful of sizes in one document.
const maxDrawCache = 16

// maxWarnings caps the warnings of one document; the rest are dropped.
// Anti-DoS guard, not spec-mandated.
const maxWarnings = 64
