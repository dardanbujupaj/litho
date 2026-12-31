package imagefile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/webp"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// webpChunk is one chunk of a WebP file's RIFF container (RFC 9649, 2.4).
type webpChunk struct {
	fourCC string
	body   []byte
}

// errWebPChunks reports a RIFF container whose chunks do not lie in it.
var errWebPChunks = errors.New("chunks run past the file")

// webpChunks splits the RIFF payload of a WebP file into its chunks, each
// padded to an even length (RFC 9649, 2.3).
func webpChunks(data []byte) ([]webpChunk, error) {
	if len(data) < 12 {
		return nil, errWebPChunks
	}
	end := min(int64(binary.LittleEndian.Uint32(data[4:]))+8, int64(len(data)))
	var chunks []webpChunk
	for i := int64(12); i+8 <= end; {
		size := int64(binary.LittleEndian.Uint32(data[i+4:]))
		if i+8+size > end {
			return nil, errWebPChunks
		}
		chunks = append(chunks, webpChunk{fourCC: string(data[i : i+4]), body: data[i+8 : i+8+size]})
		i += 8 + size + size&1
	}
	return chunks, nil
}

// frameSize returns the size a VP8 or VP8L bitstream states in its header
// (RFC 6386, 9.1: 14 bits each past the start code; RFC 9649, 3.2: 14
// bits each past the signature byte, less one).
func frameSize(c webpChunk) (int, int, error) {
	switch c.fourCC {
	case "VP8 ":
		b := c.body
		if len(b) < 10 || b[3] != 0x9d || b[4] != 0x01 || b[5] != 0x2a {
			return 0, 0, errors.New("a VP8 frame without its start code")
		}
		return int(binary.LittleEndian.Uint16(b[6:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[8:]) & 0x3fff), nil
	case "VP8L":
		b := c.body
		if len(b) < 5 || b[0] != 0x2f {
			return 0, 0, errors.New("a VP8L bitstream without its signature")
		}
		v := binary.LittleEndian.Uint32(b[1:])
		return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, nil // fits int: 14 bits each, plus one
	}
	return 0, 0, fmt.Errorf("a %q chunk where a bitstream belongs", c.fourCC)
}

// webpFile is what the chunks of a WebP file hold (RFC 9649, 2.7).
type webpFile struct {
	// width and height are the canvas's, 0 for a file without a VP8X chunk,
	// which no animation goes without.
	width, height int
	animated      bool
	icc, exif     []byte
	// still is the bitstream of a still picture and frame the first ANMF
	// chunk of an animation, nil for none.
	still, frame *webpChunk
}

// readWebPFile reads the chunks of the WebP file data.
func readWebPFile(data []byte) (*webpFile, error) {
	chunks, err := webpChunks(data)
	if err != nil {
		return nil, malformed("WebP", err)
	}
	if len(chunks) == 0 {
		return nil, malformed("WebP", errors.New("no chunk"))
	}
	f := &webpFile{}
	for i := range chunks {
		c := &chunks[i]
		switch c.fourCC {
		case "VP8X":
			if len(c.body) < 10 {
				return nil, malformed("WebP", errors.New("a short VP8X chunk"))
			}
			f.animated = c.body[0]&0x02 != 0
			f.width = int(uint32(c.body[4])|uint32(c.body[5])<<8|uint32(c.body[6])<<16) + 1  // fits int: 24 bits, plus one
			f.height = int(uint32(c.body[7])|uint32(c.body[8])<<8|uint32(c.body[9])<<16) + 1 // fits int: 24 bits, plus one
		case "ICCP":
			f.icc = c.body
		case "EXIF":
			f.exif = c.body
		case "VP8 ", "VP8L":
			if f.still == nil {
				f.still = c
			}
		case "ANMF":
			if f.frame == nil {
				f.frame = c
			}
		}
	}
	return f, nil
}

// readWebP reads a WebP file (RFC 9649): a still picture, or the first
// frame of an animation composed on its canvas as a viewer shows it, the
// rest of the canvas transparent, as browsers leave it whatever the
// background colour of the ANIM chunk, which the format makes a hint
// (RFC 9649, 2.7.1.1). Every size a header states, the canvas's and the
// bitstream's, is checked against the pixel cap before decoding. Its
// colours are read in its ICCP profile when it carries one, else as sRGB,
// written as DeviceRGB; its EXIF chunk gives its orientation and title. A
// WebP file states no resolution.
func readWebP(ctx context.Context, data []byte, o *Options, fn func(*Picture) error) (Info, error) {
	f, err := readWebPFile(data)
	if err != nil {
		return Info{}, err
	}
	exif := EXIF{Orientation: 1}
	if f.exif != nil {
		exif = ReadEXIF(bytes.TrimPrefix(f.exif, []byte("Exif\x00\x00")))
	}
	icc, reason := readProfile(f.icc, o.PDF14)
	o.warn(reason)
	var pic *Picture
	if f.animated {
		pic, err = readWebPFrame(ctx, f, icc)
	} else {
		if f.still == nil {
			return Info{}, malformed("WebP", errors.New("no bitstream"))
		}
		w, h, ferr := frameSize(*f.still)
		if ferr != nil {
			return Info{}, malformed("WebP", ferr)
		}
		if err := checkSize(ctx, w, h); err != nil {
			return Info{}, err
		}
		cw, ch := f.width, f.height
		if cw == 0 {
			cw, ch = w, h
		}
		if err := checkSize(ctx, cw, ch); err != nil {
			return Info{}, err
		}
		if cw != w || ch != h {
			return Info{}, malformed("WebP", fmt.Errorf("a canvas of %d by %d pixels holding a picture of %d by %d", cw, ch, w, h))
		}
		pic, err = decodeWebP(ctx, data, w, h, icc)
	}
	if err != nil {
		return Info{}, err
	}
	pic.Orientation, pic.Title = exif.Orientation, exif.Title
	return Info{Title: exif.Title}, fn(pic)
}

// decodeWebP decodes the still WebP file data of w by h pixels.
func decodeWebP(ctx context.Context, data []byte, w, h int, icc *profile) (*Picture, error) {
	src, err := decoded(ctx, w, h, color.NRGBAModel, func() (image.Image, error) {
		img, err := webpImage(data)
		if err != nil {
			return nil, malformed("WebP", err)
		}
		return img, nil
	}, encodeOptions{icc: icc})
	if err != nil {
		return nil, err
	}
	return &Picture{Source: src, Width: w, Height: h}, nil
}

// webpImage decodes the still WebP file data. golang.org/x/image/webp
// hands on a lossy picture's planes as the bitstream holds them, in the
// studio range of ITU-R BT.601, luma from 16 to 235 and chroma from 16 to
// 240 (RFC 9649, 2.5; RFC 6386, 9.2), in an image type Go reads in JFIF's
// full range, which draws black as dark gray and white as light gray:
// webpImage widens them to it, each within half a level, and a sample
// past its range to the end.
func webpImage(data []byte) (image.Image, error) {
	img, err := webp.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	switch p := img.(type) {
	case *image.YCbCr:
		widenStudioRange(p)
	case *image.NYCbCrA:
		widenStudioRange(&p.YCbCr)
	}
	return img, nil
}

// studioLuma and studioChroma map the samples of the studio range to the
// full one, those past its ends to the end.
var studioLuma, studioChroma = func() (luma, chroma [256]uint8) {
	for v := range 256 {
		luma[v] = uint8(min(max(math.Round(float64(v-16)*255/219), 0), 255))
		chroma[v] = uint8(min(max(math.Round(128+float64(v-128)*255/224), 0), 255))
	}
	return luma, chroma
}()

// widenStudioRange maps p's planes from the studio range to the full one.
func widenStudioRange(p *image.YCbCr) {
	for i, v := range p.Y {
		p.Y[i] = studioLuma[v]
	}
	for i, v := range p.Cb {
		p.Cb[i] = studioChroma[v]
	}
	for i, v := range p.Cr {
		p.Cr[i] = studioChroma[v]
	}
}

// webpFrame is the first frame of an animated WebP file: its place on the
// canvas, and the frame as a still file of its own.
type webpFrame struct {
	x, y, width, height int
	still               []byte
}

// firstFrame returns the first frame of the animation f (RFC 9649, 2.7.1.2).
func (f *webpFile) firstFrame() (*webpFrame, error) {
	if f.frame == nil {
		return nil, malformed("WebP", errors.New("an animation without a frame"))
	}
	body := f.frame.body
	if len(body) < 16 {
		return nil, malformed("WebP", errors.New("an animation frame without its header"))
	}
	u24 := func(b []byte) int { return int(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16) } // fits int: 24 bits
	x, y := 2*u24(body), 2*u24(body[3:])
	fw, fh := u24(body[6:])+1, u24(body[9:])+1
	if x+fw > f.width || y+fh > f.height {
		return nil, malformed("WebP", fmt.Errorf("a frame of %d by %d pixels at %d, %d past a canvas of %d by %d", fw, fh, x, y, f.width, f.height))
	}
	frame := append([]byte("RIFF\x00\x00\x00\x00WEBP"), body[16:]...)
	sub, err := webpChunks(frameWithSize(frame))
	if err != nil {
		return nil, malformed("WebP frame", err)
	}
	var alph, bits *webpChunk
	for i := range sub {
		switch sub[i].fourCC {
		case "ALPH":
			if alph == nil {
				alph = &sub[i]
			}
		case "VP8 ", "VP8L":
			if bits == nil {
				bits = &sub[i]
			}
		}
	}
	if bits == nil {
		return nil, malformed("WebP", errors.New("an animation frame without a bitstream"))
	}
	bw, bh, err := frameSize(*bits)
	if err != nil {
		return nil, malformed("WebP", err)
	}
	if bw != fw || bh != fh {
		return nil, malformed("WebP", fmt.Errorf("a frame of %d by %d pixels holding a bitstream of %d by %d", fw, fh, bw, bh))
	}
	// The frame as a still file of its own: its alpha chunk, when it has
	// one, under a VP8X header that announces it (RFC 9649, 2.7.1).
	var still bytes.Buffer
	still.WriteString("RIFF\x00\x00\x00\x00WEBP")
	if alph != nil {
		vp8x := []byte{0x10, 0, 0, 0, byte(fw - 1), byte((fw - 1) >> 8), byte((fw - 1) >> 16), byte(fh - 1), byte((fh - 1) >> 8), byte((fh - 1) >> 16)} //nolint:gosec // G115: the three bytes of a frame size, at most 2^24 by RFC 9649, 2.7.1.2
		writeChunk(&still, "VP8X", vp8x)
		writeChunk(&still, "ALPH", alph.body)
	}
	writeChunk(&still, bits.fourCC, bits.body)
	return &webpFrame{x: x, y: y, width: fw, height: fh, still: frameWithSize(still.Bytes())}, nil
}

// firstImage decodes the first frame of the animation f and composes it at
// its offset on f's canvas, transparent around it. A frame smaller than the
// canvas is charged to mem while it is copied there; the caller charges the
// canvas.
func (f *webpFile) firstImage(mem *limits.Budget) (image.Image, error) {
	frame, err := f.firstFrame()
	if err != nil {
		return nil, err
	}
	whole := frame.width == f.width && frame.height == f.height
	if !whole {
		held, err := mem.ChargePicture(frame.width, frame.height, color.NRGBAModel)
		if err != nil {
			return nil, err
		}
		defer mem.Release(held)
	}
	img, err := webpImage(frame.still)
	if err != nil {
		return nil, malformed("WebP frame", err)
	}
	if whole {
		return img, nil
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, f.width, f.height))
	draw.Draw(canvas, image.Rect(frame.x, frame.y, frame.x+frame.width, frame.y+frame.height), img, image.Point{}, draw.Src)
	return canvas, nil
}

// readWebPFrame reads the first frame of the animation f on its canvas.
func readWebPFrame(ctx context.Context, f *webpFile, icc *profile) (*Picture, error) {
	if err := checkSize(ctx, f.width, f.height); err != nil {
		return nil, err
	}
	src, err := decoded(ctx, f.width, f.height, color.NRGBAModel, func() (image.Image, error) {
		return f.firstImage(limits.BudgetFrom(ctx))
	}, encodeOptions{icc: icc})
	if err != nil {
		return nil, err
	}
	return &Picture{Source: src, Width: f.width, Height: f.height}, nil
}

// writeChunk writes a RIFF chunk, padded to an even length.
func writeChunk(b *bytes.Buffer, fourCC string, body []byte) {
	b.WriteString(fourCC)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(len(body))) //nolint:gosec // G115: a chunk body cut from a file of at most the input cap
	b.Write(size[:])
	b.Write(body)
	if len(body)%2 == 1 {
		b.WriteByte(0)
	}
}

// frameWithSize sets the RIFF size of a container built in memory.
func frameWithSize(data []byte) []byte {
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8)) //nolint:gosec // G115: a container of at most the input cap
	return data
}
