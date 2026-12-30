package office

import "encoding/binary"

// The resolutions [Density] accepts, in pixels per inch: a stated
// resolution outside them is a writer's mistake, and the picture takes
// the default resolution.
const (
	minDensity = 10.0
	maxDensity = 10_000.0
)

// Density returns the resolution a PNG or JPEG picture states, in pixels
// per inch across and down, false for none: a PNG's pHYs chunk in pixels
// per metre (PNG 1.2, 4.2.4.2, unit specifier 1), a JPEG's JFIF APP0
// density in dots per inch or per centimetre (JFIF 1.02, units 1 and
// 2). LibreOffice sizes a picture by it; a picture without one takes 96
// pixels per inch.
func Density(data []byte) (float64, float64, bool) {
	ok := func(x, y float64) (float64, float64, bool) {
		if x < minDensity || y < minDensity || x > maxDensity || y > maxDensity {
			return 0, 0, false
		}
		return x, y, true
	}
	const pngSig = "\x89PNG\r\n\x1a\n"
	if len(data) >= 8 && string(data[:8]) == pngSig {
		for i := 8; i+8 <= len(data); {
			n := binary.BigEndian.Uint32(data[i:])
			typ := string(data[i+4 : i+8])
			if int64(n) > int64(len(data)-i-12) {
				return 0, 0, false
			}
			end := i + 8 + int(n) // fits int: within data, checked above
			switch typ {
			case "pHYs":
				if n != 9 || data[i+16] != 1 {
					return 0, 0, false
				}
				x := float64(binary.BigEndian.Uint32(data[i+8:])) * 0.0254
				y := float64(binary.BigEndian.Uint32(data[i+12:])) * 0.0254
				return ok(x, y)
			case "IDAT", "IEND":
				return 0, 0, false
			}
			i = end + 4
		}
		return 0, 0, false
	}
	if len(data) >= 4 && data[0] == 0xFF && data[1] == 0xD8 {
		for i := 2; i+4 <= len(data) && data[i] == 0xFF; {
			marker := data[i+1]
			n := int(binary.BigEndian.Uint16(data[i+2:]))
			if marker == 0xDA || n < 2 || i+2+n > len(data) {
				return 0, 0, false
			}
			seg := data[i+4 : i+2+n]
			if marker == 0xE0 && len(seg) >= 12 && string(seg[:5]) == "JFIF\x00" {
				x, y := float64(binary.BigEndian.Uint16(seg[8:])), float64(binary.BigEndian.Uint16(seg[10:]))
				switch seg[7] {
				case 1:
					return ok(x, y)
				case 2:
					return ok(x*2.54, y*2.54)
				}
				return 0, 0, false
			}
			i += 2 + n
		}
	}
	return 0, 0, false
}
