package writer

import "errors"

// ErrUnsupportedObject is returned when the serializer encounters a PDF object
// type it cannot serialize.
var ErrUnsupportedObject = errors.New("unsupported PDF object type")

// ErrNameHoldsNull is returned, wrapped with the name, by [Serialize] when it
// meets a name holding a NUL byte, which ISO 32000-1, 7.3.5 excludes from
// every name.
var ErrNameHoldsNull = errors.New("name holds a NUL byte, which ISO 32000-1, 7.3.5 excludes from every name")

// ErrDirectStream is returned, wrapped with where the stream sits, by
// [Serialize] when it meets a stream inside a dictionary or an array. ISO
// 32000-1, 7.3.8.1 makes every stream an indirect object, so no spelling of
// such an object conforms; [HoistDirectStreams] moves each into an object of
// its own before a write.
var ErrDirectStream = errors.New("stream inside a dictionary or an array, which ISO 32000-1, 7.3.8.1 forbids: every stream is an indirect object")

// ErrCompactEncrypted is returned by [Compact] for a trailer that already
// carries /Encrypt. Encryption keys every string and stream to the number of
// the object holding it and runs over the pending set, so compaction runs
// before it, on the plaintext objects in their final numbers.
var ErrCompactEncrypted = errors.New("compaction of an encrypted document: compact before encrypting, which keys every object to its number")

// ErrRecompressionDiverged is returned, wrapped, when an image
// [RecompressImages] re-encodes lazily no longer re-encodes to the bytes it
// measured, which means its source changed between the pass and the write.
var ErrRecompressionDiverged = errors.New("a recompressed image no longer re-encodes as measured")

// ErrCompressionDiverged is returned, wrapped, when a stream [CompressStreams]
// compressed no longer compresses to the size it measured when the output is
// serialized: its source bytes changed in between.
var ErrCompressionDiverged = errors.New("a compressed stream no longer compresses as measured")

// errSamplesDiffer reports a re-encoding that does not decode to the
// samples it encodes.
var errSamplesDiffer = errors.New("the re-encoding decodes to other samples")

// errTooManyColors stops the gathering of an image's colours at the first
// colour past those an Indexed space holds.
var errTooManyColors = errors.New("more colours than an Indexed space holds")

// errResampleInput reports dimensions [resampleArea] cannot take: a target
// larger than its source or of no pixels, a source of more than
// [maxResamplePixels] pixels, or samples that do not fill the source.
var errResampleInput = errors.New("resampling: invalid dimensions")

// errObjStmFull stops the serialization of an object that would take the
// bodies of an [objStmBatch] past the bound [objStmBatch.add] was given.
var errObjStmFull = errors.New("object stream full")
