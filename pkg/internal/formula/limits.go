package formula

import "github.com/gotenberg/litho/pkg/internal/limits"

// MaxDepth is the deepest nesting of elements the walks of a source that make
// a formula follow: [limits.MaxWalkDepth], which says why no document reaches
// it. The layout itself stops at [depthLimit].
const MaxDepth = limits.MaxWalkDepth

// nodesPerLevel is the most elements of a formula, nested in one another,
// that one level of its source makes: a table of one cell takes an mtable, an
// mtr, an mtd and an mrow. [MaxDepth] is that many at the ceiling of
// [models.Limits.MaxConvertDepth].
const nodesPerLevel = limits.MaxWalkDepth / limits.MaxConvertDepthCeiling

// depthLimit returns the deepest nesting of elements a layout under mem
// follows: [nodesPerLevel] for each level of
// [models.Limits.MaxConvertDepth], which raises it.
func depthLimit(mem *limits.Budget) int {
	return min(mem.Limits().MaxConvertDepth, limits.MaxConvertDepthCeiling) * nodesPerLevel
}

// MaxAssemblyGlyphs is the most glyphs one stretched operator is built
// of (MathML Core, 5.3.1): past it the assembly stops short of its
// target with a warning. Anti-DoS guard, not spec-mandated: a target
// size comes from the formula, and an extender a font makes small would
// otherwise repeat without bound; a parenthesis a page tall takes about
// a hundred glyphs of DejaVu Math TeX Gyre.
const MaxAssemblyGlyphs = 1000
