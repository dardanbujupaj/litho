// Package dct decodes the JPEG data of a DCTDecode stream (ISO 32000-1,
// 7.4.8): sequential and progressive Huffman-coded frames of 8-bit samples
// (ITU-T T.81), with the colour transforms of Adobe Technical Note #5116
// that ISO 32000-1 defers to. [DecodeDC] gives an image at an eighth of its
// size, and a [RowDecoder] gives it a row at a time.
//
// It tolerates damage that other readers render through, where a strict
// decoder refuses the whole image: scan data that is damaged or ends early,
// which [DecodeChecked] reports and which resumes at the next restart marker,
// stray bytes between marker segments, a component identifier repeated in
// the frame, a height given by a DNL marker, and a frame that declares more
// lines than the image states.
//
// [OptimizeHuffman] re-codes a sequential JPEG losslessly with optimal
// Huffman tables, and [Encode] writes samples as a new baseline JPEG.
package dct
