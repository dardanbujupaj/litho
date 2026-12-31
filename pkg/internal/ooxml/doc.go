// Package ooxml reads Office Open XML packages (ECMA-376 Part 2, the Open
// Packaging Conventions) and the markup the WordprocessingML,
// SpreadsheetML and PresentationML converters share: the content types,
// the package and part relationships, a bounded XML element tree with
// markup compatibility resolved (ECMA-376 Part 3), the core properties,
// the theme, the simple types (twips, EMUs, colours, on/off values), the
// DrawingML pictures with their decoders, shapes, charts and SmartArt
// diagrams, VML, embedded fonts and field instructions. [NewPackage] makes
// a package in memory, for a document of another format read into OOXML
// parts.
//
// # Safety
//
// A package is untrusted input. [Open] charges the memory budget for the
// zip entries of a package of many and caps what one entry inflates to, and
// [OpenSource] can also cap the compressed bytes of the parts a conversion
// parses. [Package.ParseXML] reads a part
// as it inflates, one token at a time, holding no copy of it. It charges
// the memory budget for a long token and for the elements and text of the
// tree, and refuses a part nested deeper than
// [models.Limits.MaxConvertDepth]. XML is read with encoding/xml in strict
// mode: a document type declaration is refused, so no DTD and no external
// entity is ever read, and the only entities are the five XML predefines. A
// package opened from a part of another ([Package.OpenPart]) charges that
// part's bytes to the memory budget and is held to the same caps as one
// [Open] opens.
//
// # Strict documents
//
// ISO/IEC 29500 Strict documents name their parts and markup with the
// purl.oclc.org namespaces; the parser maps them to the Transitional ones,
// so a consumer matches one set of names. Relationship types are mapped
// the same way.
//
// # Concurrency
//
// A [Package] is not safe for concurrent use: it caches what it reads and
// counts the elements it parses.
package ooxml
