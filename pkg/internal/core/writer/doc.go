// Package writer writes PDF files.
//
// [WriteRewrite] writes a complete file and [WriteIncremental] appends an
// update to an existing one, both from the objects pending in an
// [ObjAllocator]. [Serialize] writes one object, [WriteXRefTable] and
// [WriteXRefStream] the cross-reference data.
//
// [Compact] shrinks the pending objects before a full write: it reduces and
// recompresses images, compresses streams, merges identical ones and packs
// objects into object streams.
//
// [Copier] copies objects from a source document into an allocator, [Spool]
// keeps stream data in a temporary file, and [PageFormDict] and
// [PageFormContent] make a form XObject of a page.
package writer
