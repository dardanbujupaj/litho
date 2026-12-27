// Package email reads the messages mail applications save: an Internet
// message (RFC 5322) with its MIME parts (RFC 2045 to 2049, 2183, 2231, 2387),
// the .eml files, and an Outlook item (MS-OXMSG), the .msg files. [ReadEML]
// and [ReadMSG] both return a [Message]: who wrote it, to whom and when, the
// body a mail application shows, the pictures it draws and the files it
// carries.
//
// Mail in the wild breaks its standards often, so the readers take what
// they can: a boundary that is missing, a header that is not folded right,
// an encoding that is not the one declared each cost a warning, not the
// message. A source that is no message at all fails with [office.ErrMalformed],
// and a message whose whole content is encrypted with [office.ErrEncrypted]. An
// encrypted message that a readable one forwards is a file of it.
//
// Nothing of a message is trusted. Header text comes out without control
// characters and without the characters that reorder text, a file name
// without a directory, and the parts, their nesting and their headers are
// counted against caps. The bytes of a file stay in the source until they
// are asked for.
package email
