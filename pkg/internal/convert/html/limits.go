package html

// maxTreeDepth caps the element nesting the tree builder follows: 512, the
// deepest a tree of the HTML parser goes. Anti-DoS guard, not spec-mandated:
// the builder recurses once a level. A deeper document fails with
// [ErrTooDeep].
const maxTreeDepth = 512

// maxSpan caps a colspan or a col span at 1000 and a rowspan at 65534, the
// clamps of the HTML Standard, 4.9.11 (Processing model). Spec-mandated.
const (
	maxColSpan = 1000
	maxRowSpan = 65534
)
