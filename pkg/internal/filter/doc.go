// Package filter decodes and encodes PDF stream filters.
//
// It decodes FlateDecode, LZWDecode, ASCIIHexDecode, ASCII85Decode,
// RunLengthDecode, CCITTFaxDecode, DCTDecode, JBIG2Decode, JPXDecode,
// BrotliDecode and the Identity Crypt filter, and reverses the PNG and TIFF
// predictors. It encodes FlateDecode, ASCIIHexDecode, BrotliDecode and the PNG
// predictors.
package filter
