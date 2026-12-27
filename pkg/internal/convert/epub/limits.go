package epub

import "github.com/gotenberg/litho/pkg/internal/convert/html"

// maxSpine caps the content documents of a book: 16,384. Anti-DoS guard, not
// spec-mandated: a book has a few dozen, an annotated edition a few hundred,
// and each one makes at least one page.
const maxSpine = 1 << 14

// maxManifest caps the publication resources a package document lists:
// 65,536, the bound on the entries of the package itself
// (office.MaxPackageEntries). Anti-DoS guard, not spec-mandated.
const maxManifest = 1 << 16

// maxTOCEntries caps the entries of a table of contents: 65,536, the bound
// the HTML converter puts on the outline of one document. Anti-DoS guard,
// not spec-mandated: each entry is an object of the PDF.
const maxTOCEntries = 1 << 16

// maxTOCDepth caps the nesting of a table of contents: 32. Anti-DoS guard,
// not spec-mandated: a table of contents is a few levels deep; a deeper
// entry nests as this level.
const maxTOCDepth = 32

// maxXMLElements and maxXMLDepth cap the elements of one XML document of the
// package and their nesting: the bounds the HTML converter puts on the
// document it lays out. Anti-DoS guards, not spec-mandated.
const (
	maxXMLElements = html.MaxElements
	maxXMLDepth    = html.MaxTreeDepth
)

// maxDocumentBytes caps one XML document of the package, inflated: 32 MiB,
// the bound the HTML converter puts on one resource. Anti-DoS guard, not
// spec-mandated: a chapter is a few hundred kilobytes, and reading systems
// refuse one far smaller than this.
const maxDocumentBytes = 32 << 20

// maxFontBytes caps an obfuscated font, inflated: 32 MiB, the same bound, as
// it is read whole to be restored. Anti-DoS guard, not spec-mandated.
const maxFontBytes = 32 << 20

// maxWarnings caps the distinct warnings one book gathers: 4,096. Anti-DoS
// guard, not spec-mandated: a report lists fewer (warn.MaxReported), and a
// book of thousands of documents can repeat a fault in each.
const maxWarnings = 1 << 12

// structElemCost is what one structure element costs the conversion's memory
// budget until the book is written: 512 bytes, the element itself and what
// the writer records of it.
const structElemCost = 512

// anchorCost is what the place of one element with an id costs the budget
// until the links to it are resolved: the map entry, its key and the
// destination.
const anchorCost = 160
