// Package email lays a message out as a document: a block that says who
// wrote what to whom and when, the message's body below it, then the
// messages it forwards, each with a block and a body of its own.
//
// # The block and the body never meet
//
// A message's style sheets are its sender's. The block and the body are
// therefore two HTML documents, each with its own cascade: no rule of one
// reaches the other. The body is laid out below a room left at the top of
// its first page ([htmlconv.Inset]), and clipped there, so that nothing it
// positions, drawn or only there to be extracted, covers, imitates or hides
// the block. The pages are the caller's: the @page rules of the body do not
// apply, and nothing of it reaches the bands.
//
// The caller's style sheets are trusted: they reach the block, the body, the
// pages and the bands alike.
//
// A body can draw what it wants on its own ground, a picture of another
// block included, as it can in a mail application.
package email
