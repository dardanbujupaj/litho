package epub

import "github.com/gotenberg/litho/pkg/internal/convert/html"

// maxTOCDepth caps the nesting of a table of contents: 32. Anti-DoS guard,
// not spec-mandated: a table of contents is a few levels deep; a deeper
// entry nests as this level.
const maxTOCDepth = 32

// maxXMLDepth caps the nesting of an XML document of the package: the bound the
// HTML converter puts on the document it lays out. Anti-DoS guard, not
// spec-mandated.
const maxXMLDepth = html.MaxTreeDepth

// attrCost is what one attribute of an XML document costs the budget besides its
// element ([limits.XMLElementCost]): 64 bytes, its strings' headers.
const attrCost = 64

// itemCost is what one item of the manifest, of the spine or of the table of
// contents costs the conversion's memory budget: 256 bytes, its strings and its
// entry of a list or a map, a bookmark included.
const itemCost = 256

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
