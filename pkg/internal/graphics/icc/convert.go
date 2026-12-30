package icc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// v2Version is the header version ToV2 writes: 2.4.0, the version of
// ICC.1:2001-04, the last edition of the version 2 specification. Its tag
// types are the ones v2TagTypes lists.
const v2Version = 0x02400000

// curveSampleCounts are the sample counts ToV2 tries, in order, for the
// curveType that replaces a parametric curve. It keeps the first whose linear
// interpolation (ICC.1:2001-04, 6.5.3) gives every 16-bit input within
// [curveTolerance] of the parametric value. The last count samples every
// 16-bit input, so it always qualifies: a curve then differs from its
// parametric form only by the rounding of each entry to 16 bits, the
// precision of every curveType.
var curveSampleCounts = []int{1024, 4096, 1 << 16}

// sampledCurveBytes is the most a sampled curve takes: a curveType header and
// the last of [curveSampleCounts], 16 bits each.
const sampledCurveBytes = 12 + 2<<16

// curveTolerance is the largest difference ToV2 admits between a parametric
// curve and its sampled form, at any 16-bit input: one 16-bit code value, the
// step of the curveType that holds it.
const curveTolerance = 1.0 / 65535

// maxV2Growth and maxV2Curves bound the tags of the profile ToV2 writes: that
// many times the bytes of the source, and that many sampled curves beside
// them. They are anti-DoS guards, not spec-mandated: the tags of a hostile
// profile overlap, so that a thousand of them each span the whole of it, and a
// parametric curve of 16 bytes is sampled to 128 KiB. Tags that share their
// data, as the tables of several rendering intents may, count once, since they
// are written once, and ICC.1:2010, 9.2 defines four tone curves, so no sound
// profile reaches either.
const (
	maxV2Growth = 4
	maxV2Curves = 16
)

// v2TagTypes are the tag types ICC.1:2001-04, 6.5 defines, which a version 2
// colour engine reads. ToV2 copies a tag of one of these types as it is.
//
// profileSequenceDescType ('pseq') is left out: the version 4 type nests
// multiLocalizedUnicodeType descriptions where the version 2 one nests
// textDescriptionType, so the same signature carries another layout.
var v2TagTypes = map[string]bool{
	"chrm": true, "crdi": true, "curv": true, "data": true, "devs": true,
	"dtim": true, "mft1": true, "mft2": true, "meas": true, "ncl2": true,
	"rcs2": true, "sf32": true, "scrn": true, "sig ": true, "desc": true,
	"text": true, "uf32": true, "bfd ": true, "ui16": true, "ui32": true,
	"ui64": true, "ui08": true, "view": true, "XYZ ": true,
}

// v2DescriptionTags are the tags ICC.1:2001-04, 6.4 types as
// textDescriptionType, which version 4 types as multiLocalizedUnicodeType
// (ICC.1:2010, 9.2): profileDescription, deviceMfgDesc, deviceModelDesc and
// viewingCondDesc. copyright is a textType in version 2 (6.4.13).
var v2DescriptionTags = map[string]bool{"desc": true, "dmnd": true, "dmdd": true, "vued": true}

// ToV2 re-encodes a version 4 profile as a version 2.4 profile with the same
// colour transforms, for a format that admits only version 2, such as the
// output intent of PDF/A-1 (ISO 19005-1, 6.2.2, which takes the profile of
// PDF Reference 1.4, 9.10.4, an ICC.1:1998-09 profile).
//
// The tags a colour engine reads keep their values: a tag of a type version 2
// defines is copied, and a parametric curve (ICC.1:2010, 10.18), which version
// 2 lacks, becomes a curveType sampled at every 16-bit input. Text tags change
// type alone: a multiLocalizedUnicodeType becomes the textDescriptionType or
// textType version 2 gives that tag, keeping its English record, or else its
// first. A display profile whose media white point is the PCS illuminant, as
// version 4 requires of one (ICC.1:2010, 9.2.36), gets back the display's own
// white, the illuminant mapped back through its chromatic adaptation
// (9.2.15), which is what version 2 records there (ICC.1:2001-04, 6.4.25).
// The profile ID, a version 4 header field, is cleared: version 2 reserves
// those bytes (ICC.1:2001-04, 6.1).
//
// A tag of any other version 4 type, a lutAtoBType table among them, would
// have to be resampled into another type, so ToV2 refuses the profile with
// [ErrUnsupported] rather than write one that converts colours differently.
// A version 2 profile comes back as it is. A malformed profile fails with
// [ErrMalformed], one of a version other than 2 or 4 with [ErrUnsupported],
// and one whose tags would grow past a multiple of its size with [ErrLimit].
func ToV2(data []byte) ([]byte, error) {
	p, err := Parse(data)
	if err != nil {
		return nil, err
	}
	switch p.Version {
	case 2:
		return slices.Clone(data), nil
	case 4:
	default:
		return nil, fmt.Errorf("%w: version %d profile", ErrUnsupported, p.Version)
	}

	sigs := tagOrder(data)
	tags := make(map[string][]byte, len(sigs))
	// The profile's size and offsets are ints before they are 32-bit fields,
	// and 1<<16 covers the header, the tag table and the padding.
	limit := min(maxV2Growth*int64(len(data))+maxV2Curves*sampledCurveBytes, math.MaxInt32-1<<16)
	room := limit
	// The three tone curves of an RGB profile are commonly one curve: the loop
	// carries the last one it sampled.
	var last, samples []byte
	counted := make(map[span]bool, len(sigs))
	for _, sig := range sigs {
		b := p.tags[sig]
		typ := string(b[:4])
		switch {
		case typ == "mluc" && v2DescriptionTags[sig]:
			text, err := mlucText(b)
			if err != nil {
				return nil, fmt.Errorf("tag %q: %w", sig, err)
			}
			tags[sig] = textDescription(text)
		case typ == "mluc" && sig == "cprt":
			text, err := mlucText(b)
			if err != nil {
				return nil, fmt.Errorf("tag %q: %w", sig, err)
			}
			tags[sig] = textType(text)
		case typ == "para":
			if !bytes.Equal(b, last) {
				c, _, err := readCurve(b)
				if err != nil {
					return nil, fmt.Errorf("tag %q: %w", sig, err)
				}
				last, samples = b, sampledCurve(c)
			}
			tags[sig] = samples
		case v2TagTypes[typ]:
			tags[sig] = b
		default:
			return nil, fmt.Errorf("%w: tag %q of version 4 type %q", ErrUnsupported, sig, typ)
		}
		if s := spanOf(tags[sig]); !counted[s] {
			counted[s] = true
			room -= int64(s.n)
		}
		if room < 0 {
			return nil, fmt.Errorf("%w: version 2 tags of more than %d bytes", ErrLimit, limit)
		}
	}

	if string(data[12:16]) == "mntr" {
		if wtpt, ok := displayWhite(p); ok {
			tags["wtpt"] = xyzTag(wtpt)
		}
	}

	header := slices.Clone(data[:128])
	binary.BigEndian.PutUint32(header[8:], v2Version)
	clear(header[84:100])
	return assemble(header, sigs, tags), nil
}

// span is the memory a tag's data takes: tags the source's table points at the
// same bytes share one, and so are known for one without reading them.
type span struct {
	first *byte
	n     int
}

// spanOf returns the span of b, which holds a byte or more.
func spanOf(b []byte) span { return span{&b[0], len(b)} }

// tagOrder returns the tag signatures in the order of the profile's tag
// table, so the converted profile lists them as the source does. A signature
// the table repeats is kept once, as [Parse] keeps one.
func tagOrder(data []byte) []string {
	count := intconv.Clamp(binary.BigEndian.Uint32(data[128:]))
	sigs := make([]string, 0, count)
	for i := range count {
		sig := string(data[132+12*i : 136+12*i])
		if !slices.Contains(sigs, sig) {
			sigs = append(sigs, sig)
		}
	}
	return sigs
}

// assemble writes header, a tag table of sigs and the tags, each padded to
// four bytes (ICC.1:2001-04, 6.3), and sets the profile size field. Tags of
// identical data share one copy, as the tag table admits (6.3).
func assemble(header []byte, sigs []string, tags map[string][]byte) []byte {
	// The offsets come first, so that the profile is sized once.
	size := 128 + 4 + 12*len(sigs)
	offsets := make([]int, len(sigs))
	written := make(map[string]int, len(sigs))
	placed := make(map[span]int, len(sigs))
	for i, sig := range sigs {
		tag := tags[sig]
		at, ok := placed[spanOf(tag)]
		if !ok {
			if at, ok = written[string(tag)]; !ok {
				at = size
				written[string(tag)] = at
				size += (len(tag) + 3) &^ 3
			}
			placed[spanOf(tag)] = at
		}
		offsets[i] = at
	}
	out := make([]byte, size)
	copy(out, header)
	binary.BigEndian.PutUint32(out, uint32(size))            //nolint:gosec // under 2 GiB: ToV2 bounds the tags.
	binary.BigEndian.PutUint32(out[128:], uint32(len(sigs))) //nolint:gosec // bounded by maxTags.
	for i, sig := range sigs {
		tag, at := tags[sig], offsets[i]
		entry := out[132+12*i:]
		copy(entry, sig)
		binary.BigEndian.PutUint32(entry[4:], uint32(at))       //nolint:gosec // under 2 GiB with the whole profile, which ToV2 bounds.
		binary.BigEndian.PutUint32(entry[8:], uint32(len(tag))) //nolint:gosec // under 2 GiB: ToV2 bounds the tags.
		if s := spanOf(tag); placed[s] == at {
			copy(out[at:], tag)
			placed[s] = 0 // copied
		}
	}
	return out
}

// mlucText returns the English record of a multiLocalizedUnicodeType
// (ICC.1:2010, 10.15), or its first record when it holds no English one.
func mlucText(b []byte) (string, error) {
	if len(b) < 16 {
		return "", fmt.Errorf("%w: multiLocalizedUnicode of %d bytes", ErrMalformed, len(b))
	}
	count := binary.BigEndian.Uint32(b[8:])
	size := binary.BigEndian.Uint32(b[12:])
	if size < 12 || uint64(count)*uint64(size)+16 > uint64(len(b)) {
		return "", fmt.Errorf("%w: multiLocalizedUnicode of %d records", ErrMalformed, count)
	}
	if count == 0 {
		return "", nil
	}
	pick := 0
	for i := range intconv.Clamp(count) {
		if string(b[16+i*intconv.Clamp(size):][:2]) == "en" { // fits int: i < count, count*size+16 <= len(b)
			pick = i
			break
		}
	}
	rec := b[16+pick*intconv.Clamp(size):] // fits int: pick < count, count*size+16 <= len(b) checked in uint64 above
	length, offset := binary.BigEndian.Uint32(rec[4:]), binary.BigEndian.Uint32(rec[8:])
	if uint64(offset)+uint64(length) > uint64(len(b)) || length%2 != 0 {
		return "", fmt.Errorf("%w: multiLocalizedUnicode record past its tag", ErrMalformed)
	}
	units := make([]uint16, length/2)
	for i := range units {
		units[i] = binary.BigEndian.Uint16(b[intconv.Clamp(offset)+2*i:])
	}
	return string(utf16.Decode(units)), nil
}

// asciiText returns s, up to its first NUL, as the 7-bit ASCII
// ICC.1:2001-04, 6.5.17 and 6.5.18 require, with a question mark for every
// character that is not printable ASCII.
func asciiText(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r == 0 {
			break
		}
		if r > 0x7E || r < 0x20 {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

// textDescription builds a textDescriptionType (ICC.1:2001-04, 6.5.17): the
// ASCII description, the same text as Unicode, and an empty ScriptCode
// description of the fixed 67-byte field.
func textDescription(s string) []byte {
	ascii := asciiText(s)
	b := []byte("desc\x00\x00\x00\x00")
	b = binary.BigEndian.AppendUint32(b, uint32(len(ascii)+1)) //nolint:gosec // at most half a record of a 32-bit length, plus the NUL.
	b = append(append(b, ascii...), 0)
	units := utf16.Encode([]rune(s))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(units)+1)) //nolint:gosec // at most half a record of a 32-bit length, plus the NUL.
	for _, u := range units {
		b = binary.BigEndian.AppendUint16(b, u)
	}
	b = append(b, 0, 0)
	b = append(b, 0, 0, 0)
	return append(b, make([]byte, 67)...)
}

// textType builds a textType (ICC.1:2001-04, 6.5.18): 7-bit ASCII ending in a
// NUL.
func textType(s string) []byte {
	return append(append([]byte("text\x00\x00\x00\x00"), asciiText(s)...), 0)
}

// xyzTag builds an XYZType of one value (ICC.1:2001-04, 6.5.26), each number
// held to the range of an s15Fixed16Number.
func xyzTag(v [3]float64) []byte {
	b := []byte("XYZ \x00\x00\x00\x00")
	for _, c := range v {
		fixed := numeric.ClampInt(math.Round(c*65536), math.MinInt32, math.MaxInt32)
		b = binary.BigEndian.AppendUint32(b, uint32(int32(fixed))) //nolint:gosec // clamped to 32 bits above, two's complement by definition.
	}
	return b
}

// sampledCurve builds the curveType (ICC.1:2001-04, 6.5.3) of the fewest
// [curveSampleCounts] samples of c, each rounded to 16 bits, that stays within
// [curveTolerance] of c at every 16-bit input.
func sampledCurve(c curve) []byte {
	exact := make([]float64, 1<<16)
	for i := range exact {
		exact[i] = c.eval(float64(i) / 65535)
	}
	var s sampled
	for _, n := range curveSampleCounts {
		// The last count samples the inputs of exact, i/65535, and qualifies
		// whatever its error, so it rounds exact in place.
		last := n == len(exact)
		s = exact
		if !last {
			s = make(sampled, n)
			for i := range s {
				s[i] = c.eval(float64(i) / float64(n-1))
			}
		}
		for i, v := range s {
			s[i] = math.Round(clamp01(v)*65535) / 65535
		}
		if last || curveWithin(s, exact) {
			break
		}
	}
	b := append(make([]byte, 0, 12+2*len(s)), "curv\x00\x00\x00\x00"...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(s))) //nolint:gosec // at most 1<<16, the largest of curveSampleCounts.
	for _, v := range s {
		b = binary.BigEndian.AppendUint16(b, uint16(math.Round(v*65535)))
	}
	return b
}

// curveWithin reports whether s gives every 16-bit input within
// [curveTolerance] of exact, the curve's value at that input.
func curveWithin(s sampled, exact []float64) bool {
	for i, want := range exact {
		if math.Abs(s.eval(float64(i)/65535)-want) > curveTolerance {
			return false
		}
	}
	return true
}

// displayWhite returns the white of a version 4 display profile whose media
// white point is the PCS illuminant: the illuminant through the inverse of
// the profile's chromatic adaptation matrix (ICC.1:2010, 9.2.15 and Annex
// E.3). It reports false when the profile records another white point, or no
// invertible adaptation, so that the white point it records stays.
func displayWhite(p *Profile) ([3]float64, bool) {
	wtpt, ok := p.xyzTag("wtpt")
	if !ok || !nearD50(wtpt) {
		return [3]float64{}, false
	}
	b, ok := p.tags["chad"]
	if !ok || len(b) < 44 || string(b[:4]) != "sf32" {
		return [3]float64{}, false
	}
	var m [9]float64
	for i := range m {
		m[i] = s15(b[8+4*i:])
	}
	inv, ok := invert3(m)
	if !ok {
		return [3]float64{}, false
	}
	return [3]float64{
		float64(inv[0]*d50[0]) + float64(inv[1]*d50[1]) + float64(inv[2]*d50[2]),
		float64(inv[3]*d50[0]) + float64(inv[4]*d50[1]) + float64(inv[5]*d50[2]),
		float64(inv[6]*d50[0]) + float64(inv[7]*d50[1]) + float64(inv[8]*d50[2]),
	}, true
}

// nearD50 reports whether v is the PCS illuminant to within the rounding of
// an s15Fixed16Number, which writers apply differently (0.9642 is written as
// 0xF6D5 by some and 0xF6D6 by others).
func nearD50(v [3]float64) bool {
	const tolerance = 2.0 / 65536
	for i := range v {
		if math.Abs(v[i]-d50[i]) > tolerance {
			return false
		}
	}
	return true
}

// invert3 inverts a 3x3 matrix in row-major order, reporting false when it
// is singular.
func invert3(m [9]float64) ([9]float64, bool) {
	det := float64(m[0]*(float64(m[4]*m[8])-float64(m[5]*m[7]))) - float64(m[1]*(float64(m[3]*m[8])-float64(m[5]*m[6]))) + float64(m[2]*(float64(m[3]*m[7])-float64(m[4]*m[6])))
	if math.Abs(det) < 1e-12 {
		return [9]float64{}, false
	}
	return [9]float64{
		(float64(m[4]*m[8]) - float64(m[5]*m[7])) / det, (float64(m[2]*m[7]) - float64(m[1]*m[8])) / det, (float64(m[1]*m[5]) - float64(m[2]*m[4])) / det,
		(float64(m[5]*m[6]) - float64(m[3]*m[8])) / det, (float64(m[0]*m[8]) - float64(m[2]*m[6])) / det, (float64(m[2]*m[3]) - float64(m[0]*m[5])) / det,
		(float64(m[3]*m[7]) - float64(m[4]*m[6])) / det, (float64(m[1]*m[6]) - float64(m[0]*m[7])) / det, (float64(m[0]*m[4]) - float64(m[1]*m[3])) / det,
	}, true
}
