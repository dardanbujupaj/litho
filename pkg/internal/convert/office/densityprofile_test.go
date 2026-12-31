package office

import (
	"encoding/binary"
	"testing"
)

// TestDensity_BehindALargeProfile reads the resolution of a PNG whose colour
// profile, as long as a printer's, comes before it.
func TestDensity_BehindALargeProfile(t *testing.T) {
	t.Parallel()
	png := pngWith(t, 11811, 1)
	const header = 8 + 12 + 13 // the signature and IHDR
	profile := binary.BigEndian.AppendUint32(nil, 1<<20)
	profile = append(profile, "iCCP"...)
	profile = append(profile, make([]byte, 1<<20+4)...)
	data := append(append(append([]byte{}, png[:header]...), profile...), png[header:]...)
	if x, y, ok := Density(data); !ok || int(x+0.5) != 300 || int(y+0.5) != 300 {
		t.Errorf("Density = %v, %v, %v; want 300 dots per inch", x, y, ok)
	}
	if _, _, ok := Density(data[:1<<19]); ok {
		t.Error("a profile cut short gives a resolution")
	}
}
