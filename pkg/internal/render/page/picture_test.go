package page

import (
	"bytes"
	"fmt"
	"image"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// unkept is a stream budget too small for a render to keep a picture, and large
// enough for the images of these tests.
const unkept = pictureEntryBytes * pictureCacheShare

// pictures is a page whose content paints object 5 as /Im, objs following it.
func pictures(content, resources string, objs ...string) fixture {
	return fixture{
		page:    "/Resources << /XObject << /Im 5 0 R /Fm 6 0 R >> " + resources + " >>",
		content: content,
		objs:    objs,
	}
}

// grey8 is an 8-bit DeviceGray image of side by side samples, dark to light.
func grey8(side int, entries string) string {
	data := make([]byte, side*side)
	for i := range data {
		data[i] = byte(i)
	}
	return stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 %s", side, side, entries), string(data))
}

// rendered draws f within lim.
func rendered(t *testing.T, f fixture, lim models.Limits) (*image.NRGBA, Report, error) {
	t.Helper()
	doc, pg := open(t, f.bytes(), lim)
	c, report, err := Render(t.Context(), doc, pg, f.options())
	if err != nil {
		return nil, report, err
	}
	return c.Image(), report, nil
}

// TestPicturesDecodedOnce paints an image of a million samples 40 times: the
// render allocates what decoding it at its first two paintings takes, and draws
// it as one that keeps no picture does. Not parallel: it reads what the process
// allocates.
func TestPicturesDecodedOnce(t *testing.T) {
	const turns, side = 40, 1000
	content := strings.Repeat("q 1 0 0 1 10 10 cm /Im Do Q ", turns)
	stencil := deflated(fmt.Sprintf("/Subtype /Image /ImageMask true /Width %d /Height %d", side, side), bytes.Repeat([]byte{0x55}, side/8*side))
	grey := func(entries string) string {
		return deflated(fmt.Sprintf("/Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray %s", side, side, entries), bytes.Repeat([]byte{0x55}, side*side))
	}
	alloc := func(f fixture, lim models.Limits) (*image.NRGBA, uint64) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		img, _, err := rendered(t, f, lim)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		runtime.ReadMemStats(&after)
		return img, after.TotalAlloc - before.TotalAlloc
	}
	cmyk := pictures(content, "", grey(""))
	cmyk.page += " /Group << /S /Transparency /I true /CS /DeviceCMYK >>"
	for name, f := range map[string]fixture{
		"image mask":            pictures(content, "", stencil),
		"image":                 pictures(content, "", grey("")),
		"soft mask":             pictures(content, "", grey("/SMask 6 0 R"), grey("")),
		"stencil":               pictures(content, "", grey("/Mask 6 0 R"), stencil),
		"blending colour space": cmyk,
	} {
		got, once := alloc(f, models.Limits{})
		// Room for the samples, and none for a picture.
		want, each := alloc(f, models.Limits{MaxStreamBytes: 2 * side * side})
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: a kept picture paints otherwise than one decoded again", name)
		}
		if once > each/5 {
			t.Errorf("%s: %d MB allocated, against %d MB decoding at each painting", name, once>>20, each>>20)
		}
	}
}

// TestPicturesKeptApart paints one image in turn under states it decodes
// otherwise in: each painting is what decoding the image for it gives.
func TestPicturesKeptApart(t *testing.T) {
	t.Parallel()
	profile := stream("/N 1", string(liftedGreyProfile()))
	form := stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Im 5 0 R >> /ColorSpace << /DefaultGray [/ICCBased 7 0 R] >> >>", "/Im Do")
	icc := "/ColorSpace [/ICCBased 7 0 R]"
	cmyk := "/Group << /S /Transparency /I true /CS /DeviceCMYK >>"
	// Each turn paints the image twice in its own cells.
	turns := func(states ...string) string {
		var b strings.Builder
		for turn := range 3 {
			for i, s := range states {
				fmt.Fprintf(&b, "q %s 1 0 0 1 %d %d cm 20 0 0 20 0 0 cm %s Q ", strings.TrimSuffix(s, "/Fm Do"), 25*i, 30*turn,
					map[bool]string{true: "/Fm Do", false: "/Im Do"}[strings.HasSuffix(s, "/Fm Do")])
			}
		}
		return b.String()
	}
	native := pictures(turns("", "/Half gs"), "/ExtGState << /Half << /ca 0.5 >> >>", stream("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceCMYK", "\x00\xff\xff\x80"), form, profile)
	native.page += " " + cmyk
	for name, tc := range map[string]struct {
		f   fixture
		lim models.Limits
	}{
		"rendering intent":      {f: pictures(turns("", "/AbsoluteColorimetric ri"), "", grey8(4, icc), form, profile)},
		"black point":           {f: pictures(turns("", "/Off gs"), "/ExtGState << /Off << /UseBlackPtComp /OFF >> >>", grey8(4, icc), form, profile)},
		"default colour space":  {f: pictures(turns("", "/Fm Do"), "", grey8(4, "/ColorSpace /DeviceGray"), form, profile)},
		"blending colour space": {f: native},
		"reduced to its size":   {f: pictures(turns("", "0.1 0 0 0.1 0 0 cm", "0.3 0 0 0.3 0 0 cm"), "", grey8(100, "/ColorSpace /DeviceGray"), form, profile), lim: models.Limits{MaxImagePixels: 5000}},
		"mask reduced to its size": {f: pictures(turns("", "0.1 0 0 0.1 0 0 cm", "0.3 0 0 0.3 0 0 cm"), "",
			grey8(4, "/ColorSpace /DeviceGray /SMask 6 0 R"), grey8(100, "/ColorSpace /DeviceGray"), profile), lim: models.Limits{MaxImagePixels: 5000}},
	} {
		kept, again := tc.lim, tc.lim
		again.MaxStreamBytes = unkept
		got, report, err := rendered(t, tc.f, kept)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		want, wantReport, err := rendered(t, tc.f, again)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(got.Pix, want.Pix) || report.ReducedImages != wantReport.ReducedImages {
			t.Errorf("%s: kept pictures paint otherwise than decoded ones, reduced %d and %d", name, report.ReducedImages, wantReport.ReducedImages)
		}
		// The states show: a page alike under all of them would tell nothing.
		if at(t, got, 2, 98) == at(t, got, 27, 98) && at(t, got, 18, 82) == at(t, got, 43, 82) {
			t.Errorf("%s: the states draw the image alike", name)
		}
	}
}

// TestPicturesGiveWay checks that the pictures a render keeps take only the room
// its offscreen rasters leave, and no more than their share.
func TestPicturesGiveWay(t *testing.T) {
	t.Parallel()
	const budget = 1000 // pixels, of 16 bytes
	r := &renderer{budget: budget, offscreen: &offscreen{}, work: newWork(1, budget), pictures: newPictureCache(models.Limits{MaxStreamBytes: 12_000 * pictureCacheShare})}
	kept := func(n int) bool {
		key := pictureKey{}
		key.ref.ObjectNum = n
		_, ok := r.pictures.Get(key)
		return ok
	}
	keep := func(n, samples int) {
		key := pictureKey{}
		key.ref.ObjectNum = n
		r.keepPicture(key, &picture{img: image.NewGray(image.Rect(0, 0, samples-pictureEntryBytes, 1))})
	}
	keep(1, 5000)
	keep(2, 5000)
	keep(3, 13_000)
	if !kept(1) || !kept(2) || kept(3) {
		t.Fatal("two pictures within the share are not kept, or one past it is")
	}
	keep(4, 5000)
	if kept(1) || !kept(2) || !kept(4) {
		t.Fatal("the picture used longest ago did not make room")
	}
	release, err := r.reserve(budget - 6000/canvasPixelBytes)
	if err != nil || kept(2) || !kept(4) || r.pictures.Held() != 5000 {
		t.Fatalf("a raster left %d bytes of pictures, %v, want the one it leaves room for", r.pictures.Held(), err)
	}
	keep(5, 7000)
	if kept(5) {
		t.Error("a picture took the room of a raster")
	}
	release()
	if _, err := r.reserve(budget); err != nil || r.pictures.Held() != 0 {
		t.Errorf("a raster of the whole budget left %d bytes of pictures, %v", r.pictures.Held(), err)
	}
}
