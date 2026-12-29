package writer

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
)

// DeflaterState is what the compressor of a [Deflater] holds once it has
// compressed a stream: the zlib writer at the default level, its hash
// tables, block buffers, and the history of its matches, which it makes when
// it compresses its first block. TestDeflaterStateCoversACompressedStream
// fails when the compressor of the Go release outgrows it.
const DeflaterState = 1088 << 10

// Deflater compresses streams one after another with one zlib writer at
// the default level and one output buffer, both reset between streams. A
// new zlib writer allocates [DeflaterState] bytes before its first output:
// a writer that compresses one stream a page builds that state once, not
// once a page.
//
// A Deflater is used by one goroutine. Its zero value is ready to use, and
// it holds nothing beyond its value once dropped.
type Deflater struct {
	z   *zlib.Writer
	buf bytes.Buffer
}

// Deflate returns data zlib-compressed, the format the FlateDecode filter
// reads (ISO 32000-1, 7.4.4), in a slice of its own whose capacity is its
// length. A zlib writer reset is in the state a new one starts in
// (compress/flate, Writer.Reset), so the bytes are the ones a new writer
// writes.
func (d *Deflater) Deflate(data []byte) ([]byte, error) {
	return d.deflateParts(data, nil)
}

// deflateParts returns what [Deflater.Deflate] returns for head followed by
// tail, for a caller that would otherwise join the two. The compressor writes
// a block once its window is full, so where the writes are cut moves no byte.
func (d *Deflater) deflateParts(head, tail []byte) ([]byte, error) {
	d.buf.Reset()
	d.reset(&d.buf)
	for _, part := range [...][]byte{head, tail} {
		if _, err := d.z.Write(part); err != nil {
			return nil, fmt.Errorf("compressing: %w", err)
		}
	}
	if err := d.z.Close(); err != nil {
		return nil, fmt.Errorf("compressing: %w", err)
	}
	out := make([]byte, d.buf.Len())
	copy(out, d.buf.Bytes())
	return out, nil
}

// DeflateTo writes to dst the bytes [Deflater.Deflate] returns for those of
// src, as it reads them.
func (d *Deflater) DeflateTo(dst io.Writer, src io.Reader) error {
	d.reset(dst)
	if _, err := io.Copy(d.z, src); err != nil {
		return fmt.Errorf("compressing: %w", err)
	}
	if err := d.z.Close(); err != nil {
		return fmt.Errorf("compressing: %w", err)
	}
	return nil
}

// reset makes the compressor write a new stream to dst.
func (d *Deflater) reset(dst io.Writer) {
	if d.z == nil {
		d.z = zlib.NewWriter(dst)
	} else {
		d.z.Reset(dst)
	}
}

// Held returns the bytes d keeps between streams: [DeflaterState] once it
// has compressed one, and the capacity of its output buffer, which grows
// to the largest stream it has compressed.
func (d *Deflater) Held() int64 {
	if d.z == nil {
		return 0
	}
	return DeflaterState + int64(d.buf.Cap())
}
