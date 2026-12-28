package css

// maxCalcDepth is the deepest calc() and its parentheses nest: 100, past which
// a value is invalid, as in Chromium (kMaxExpressionDepth).
const maxCalcDepth = 100

// maxVarTokens caps the tokens of one value after var() substitution: 65,536,
// past which the value is invalid at computed-value time, as in Chromium
// (kMaxSubstitutionTokens) and as CSS Variables 1, 3.3 asks, so that a chain
// of variables that double at each step does not grow without end.
const maxVarTokens = 1 << 16

// stepsPerCheck is how many steps the matcher spends between two checks of its
// context, a step being one compound selector tested against one element,
// passedOverPerStep rules of an element's index buckets passed over untested,
// one custom property copied, one token substituted, one keyframe block an
// animated property is looked up in or one longhand computed for an animation:
// one element can spend them all, against a selector that searches its subtree
// for each of thousands of rules. They take 10 to 40 ms.
const stepsPerCheck = 1 << 20

// passedOverPerStep is how many rules the cascade passes over without a
// compound test (the ancestor filter rejects them, or they belong to another
// tree scope) for one step: 8, what one step costs over what one rule passed
// over costs, rounded down to a power of two.
//
// # Corpus evidence
//
//   - probe, html: one rule passed over costs 1.95 ns (64,000 rules for
//     spans under a class no element has, over 64,000 spans: 8.2 billion
//     passed over in 15.9 s of Compute); one step of an honest page costs
//     19.2 ns (html-report-l: 31.3 ms of Compute for 1.63 million steps)
//     and 36.9 ns (md-report-l: 57.2 ms for 1.54 million), 9.8 and 18.9
//     times as much.
const passedOverPerStep = 8

// maxWarnings caps the warnings a Computed or a Stylesheet keeps: 128.
// Past it a warning says how many were dropped. Anti-DoS guard, not
// spec-mandated.
const maxWarnings = 128

// maxFontSize caps a computed font size: 10 000 points. Wider than any
// page a converter produces. Anti-DoS guard, not spec-mandated: it keeps
// lengths finite and the layout engine's arithmetic exact.
const maxFontSize = 10000

// maxLength caps the magnitude of a computed length: 10^7 points, about 3.5
// km. Anti-DoS guard, not spec-mandated: it keeps every length finite.
const maxLength = 1e7
