// Package rtf reads the Rich Text Format (RTF Specification 1.9.1): it cuts
// a source into groups, control words and text ([Lexer]), and puts the text
// back together from its code pages and Unicode escapes ([Text]).
//
// It knows no destination and no property: what a control word means is the
// caller's. The converter of RTF documents and the reader of the rich text
// of an email share it.
//
// The lexer holds one buffer of its source, whatever the size of its
// pictures and embedded objects: a [Token] says where its bytes lie, and
// [DataReader] reads the data of a picture from there.
package rtf
