package ooxml

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestVMLPicture reads a v:imagedata (ECMA-376 Part 4, 14.1.2.11): its
// relationship under either name, its crop and its tones as fractions or
// 65536ths, and what its shape says of it.
func TestVMLPicture(t *testing.T) {
	t.Parallel()
	root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`>`+
		`<v:shape alt=" A "><v:imagedata r:id="rId1" o:title="T"/></v:shape>`+
		`<v:shape><v:imagedata o:relid="rId2" o:title="T" cropleft="16384f" croptop="-6554f" cropright=".5" gain="2" blacklevel="-16384f"/></v:shape>`+
		`<v:shape/></w:pict>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	ks := root.Kids()
	ref := func(i int) PictureRef { return VMLPicture(ks[i].Child(NSV, "imagedata")) }
	if r := ref(0); r.Embed != "rId1" || r.Crop != [4]float64{} || r.Bright != 0 || r.Contrast != 0 {
		t.Errorf("plain picture %+v", r)
	}
	r := ref(1)
	var crop [4]float64
	crop[css.Left], crop[css.Top], crop[css.Right] = 0.25, -6554.0/65536, 0.5
	if r.Embed != "rId2" || r.Crop != crop || r.Bright != -0.5 || r.Contrast != 1 {
		t.Errorf("cropped picture %+v, want a crop of %v", r, crop)
	}
	if r := ref(2); r.Embed != "" {
		t.Errorf("a shape without a picture names %q", r.Embed)
	}
	for i, want := range []string{"A", "T", ""} {
		if got := VMLAlt(ks[i]); got != want {
			t.Errorf("shape %d says %q, want %q", i, got, want)
		}
	}
}
