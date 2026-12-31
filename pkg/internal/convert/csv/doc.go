// Package csv converts a comma-separated values file (RFC 4180) to the
// typeset model as LibreOffice Calc opens one: it reads the file in the
// encoding it finds, ends the fields at the separators the options name,
// else at the one a first "sep=" line states, else at the one it detects,
// a field quoted with double quotes holding any of them, detects numbers,
// percentages, currency amounts, booleans, dates and times as Calc's
// Standard column type does in the options' locale, en-US without one,
// unless the options keep every field as text, and fills one sheet, named
// after the source file, Sheet1 without a name, and printed without a
// page header, its columns sized as Calc sizes them after an import, into
// a sheet.Document, which sheet.Convert paginates and lays out as a
// spreadsheet prints. LibreOffice is the reference wherever the
// specification leaves room or LibreOffice departs from it; see
// [Convert].
package csv
