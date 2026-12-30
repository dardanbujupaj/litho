// Package glyph maps the character codes a content stream shows to the glyphs
// a renderer draws (ISO 32000-1, 9.6 and 9.7).
//
// [Cache.Font] loads a font dictionary into a [Font], and caches the [Font] of
// an indirect one. A [Font] splits a shown string into character codes
// ([Font.Codes]) and resolves each code ([Font.Glyph]) to a [Glyph]: its
// outline in glyph space, the matrix from glyph space to text space, its
// advance and, for a Type 3 font, the glyph description to run.
//
// # Code to glyph
//
//   - A Type 1 or bare CFF program selects a glyph by the name the code takes
//     through /Encoding, /BaseEncoding and /Differences over the program's
//     built-in encoding (9.6.6.1, 9.6.6.2).
//   - A simple font with an embedded TrueType or OpenType program follows
//     9.6.6.4. A TrueType font whose Symbolic flag is clear and that names an
//     encoding or sets the Nonsymbolic flag, and a font of any other subtype,
//     looks the glyph name's character up in the (3,1) cmap, or its Mac OS
//     Roman code in the (1,0) cmap. Any other TrueType font looks the code up
//     in the (3,0) cmap at 0x0000, 0xF000, 0xF100 and 0xF200, then in the
//     (1,0) cmap. A route that finds nothing falls to the other, then to the
//     post table and the lenient lookups PDF.js makes.
//   - Type 0 fonts split the string by their encoding CMap's codespace ranges
//     (9.7.6.2) and map each code to a CID. A CIDFontType0 program selects the
//     CID through its charset, a CIDFontType2 program through /CIDToGIDMap,
//     Identity or a stream (9.7.4.2, Table 117).
//   - Type 3 fonts name a /CharProcs glyph description, drawn through
//     /FontMatrix with the font's /Resources (9.6.5).
//
// A code that selects no glyph the program holds draws the program's .notdef
// glyph (9.6.6.3, 9.7.6.3), and nothing when the program holds none, as a
// bare CFF program with an empty CharStrings INDEX does.
//
// # Advance
//
// The advance is the width the PDF declares, read as text extraction reads it
// ([typography.Font.CodeWidth]), never the program's own advance: ISO
// 32000-1, 9.2.4 makes the font dictionary's widths govern glyph positioning.
//
// # Fonts the document does not embed
//
// litho bundles no font program. A font without an embedded program, or whose
// program will not parse, asks [Options.Substitutes] for a program, first by
// its own name, then, for a CIDFont of an Adobe CJK character collection, by
// the faces that cover the collection's script, then by the standard 14 font
// whose metrics stand in for it, chosen by name or failing that by its
// descriptor's /Flags. Where Helvetica stands in for a narrow face, litho asks
// for Helvetica-Narrow before it.
//
// A simple font's code selects the substitute's glyph by its glyph name or the
// character it stands for. A Type 0 font's code selects it by the character
// the font's /ToUnicode CMap, its Adobe collection's UCS2 CMap or, for a
// non-embedded Identity CIDFontType2, the glyph order PDF.js knows for the
// face it names gives it; never by its CID as a substitute glyph index:
// /CIDToGIDMap indexes the embedded program alone (9.7.4.2, Table 117).
//
// The advance stays the declared /W or /W2 metric (9.7.4.3). A substitute
// glyph whose advance differs from the declared width is scaled horizontally
// to it, as viewers draw it. A font no substitute serves, and a glyph its
// substitute lacks, draws a placeholder: a hollow box as wide as the declared
// width and as tall as the font's bounding box. A code that stands for white
// space, a simple font's unnamed code 32 and a code with no width get no box.
// With a substitute, a simple font's code that stands for no glyph, unnamed by
// its encoding and given no character, draws nothing. [Glyph.Source] says
// which path each glyph took.
//
// # Concurrency
//
// A [Cache] is safe for concurrent use. A [Font] is immutable once loaded and
// safe for concurrent use.
package glyph
