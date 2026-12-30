// Package office holds what the Office document converters share: the
// [Options] they take, the errors they return, the caps their package
// readers hold a zip archive to ([MaxPackageEntries], [EntryRoom],
// [ReadEntry]), the numeral systems of Office's list numbering
// ([Numeral], [Autonumber]) and the comments printed in the margin
// ([MarginNotes]). A converter reads its document model, builds a
// layout.Node tree in the vocabulary of css.Style, and lays it out with
// layout.Layout; it parses CSS only for the HTML a document embeds. The
// spreadsheet converters share the model and the builder of the sheet
// package.
package office
