// Package odf reads OpenDocument packages (ODF 1.3, Part 2) and the
// parts of their XML documents (ODF 1.3, Part 3) the OpenDocument
// converters share: the zip package or the flat single-document form,
// the manifest, the content, styles and meta documents as element trees,
// the font-face declarations, the style families with their property
// resolution (default styles, parent chains, the automatic styles of both
// documents), the list styles, the page layouts and the master pages. It
// also reads what the converters draw alike: charts, formulas, shape
// geometries and dimension lines.
//
// What is specific to one document type, text, spreadsheet or
// presentation, stays in its converter. Every read is bounded: a cap
// limits the package's entries, the memory budget is charged what is
// read, elements nest no deeper than [models.Limits.MaxConvertDepth], and
// no DTD is processed. A document stored in the clear is parsed as its
// entry inflates, one token of bounded size at a time, so no copy of the
// entry is held beside its tree.
package odf
