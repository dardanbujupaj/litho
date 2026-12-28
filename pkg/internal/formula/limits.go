package formula

import "github.com/gotenberg/litho/pkg/internal/limits"

// MaxDepth is the deepest nesting of elements the walks of a formula follow:
// [limits.MaxWalkDepth], which says why no document reaches it.
const MaxDepth = limits.MaxWalkDepth

// MaxAssemblyGlyphs is the most glyphs one stretched operator is built
// of (MathML Core, 5.3.1): past it the assembly stops short of its
// target with a warning. Anti-DoS guard, not spec-mandated: a target
// size comes from the formula, and an extender a font makes small would
// otherwise repeat without bound; a parenthesis a page tall takes about
// a hundred glyphs of DejaVu Math TeX Gyre.
const MaxAssemblyGlyphs = 1000
