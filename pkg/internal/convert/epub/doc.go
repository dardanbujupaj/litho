// Package epub converts an EPUB 2 or EPUB 3 book to the typeset model. It
// reads the container and the package document (EPUB 3.3, 4 and 5; OPF 2.0.1),
// hands each content document of the spine to the HTML converter, and joins
// what comes back into one document: [Convert].
//
// # One document at a time
//
// Each content document is laid out alone ([html.ConvertPart]), under its own
// style sheets, on pages that follow those of the document before it, and
// its pages go to the sink before the next one is read: a conversion holds
// one chapter, whatever the length of the book. What the chapters share is
// read once: their style sheets, their fonts, their raster pictures. The
// pages all go to one file, which embeds each font once, and whose links and
// bookmarks reach any chapter: the destination of a link to another chapter
// is filled in once every chapter has its pages.
//
// Only a header or a footer that shows the page count of the book costs a
// second layout, as no page of the first chapter can be written before the
// last one is laid out.
//
// # XML, not HTML
//
// A content document is XHTML. An HTML parser reads a self-closed element
// ("<a id='p12'/>", "<td/>") as one left open, and books are full of them,
// so the package parses XML into the tree the HTML converter takes. A
// document that is not well-formed falls back to the HTML parser, as reading
// systems do.
//
// # Protection
//
// A book under a copy protection is refused ([office.ErrEncrypted]). The
// font obfuscation of EPUB (3.3, 4.4) and the older one of Adobe are no
// protection of the book: the key is its public identifier. Those fonts are
// restored and embedded.
package epub
