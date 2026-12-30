// Package rtf converts an RTF document (Rich Text Format Specification
// 1.9.1) to the typeset model.
//
// The format is Word's own model written as text: its sections, paragraphs,
// runs, tables, lists and shapes are those of WordprocessingML under other
// names. The package reads a source into the parts of the DOCX document
// that says the same (ooxml.NewPackage), as element trees, and package docx
// lays them out: both formats share one layout, one set of options and one
// set of warnings, and print as Word prints them.
//
// Properties are written against the paragraph's style. An RTF source
// repeats at each paragraph and run the properties of its style, and a
// reader takes what the text states, not what the style adds; a style
// therefore gives its name and outline level, and stands for the properties
// it shares with the text.
//
// Pictures stay in the source until they are drawn: a part of the package
// reads their digits from where they lie. The data of embedded objects is
// passed over.
//
// # Not supported
//
// Reported as left out: pictures in the Macintosh PICT format and
// device-dependent bitmaps, and embedded objects without a result. A picture
// bullet prints as the text of its level, without a warning. Fonts embedded
// in the source are not read.
package rtf
