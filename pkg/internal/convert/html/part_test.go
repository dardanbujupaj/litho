package html

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// partDoc parses the source of a part.
func partDoc(t *testing.T, src string) *dom.Node {
	t.Helper()
	doc, err := dom.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestConvertPart_ResolvesAgainstItsPath(t *testing.T) {
	res := fstest.MapFS{
		"a/one.css":   {Data: []byte("p { font-size: 40px }")},
		"a b/two.css": {Data: []byte("p { font-size: 20px }")},
	}
	shared := NewShared(testFonts(t))
	for _, tc := range []struct {
		path string
		href string
		size float64
	}{
		{"a/c.xhtml", "one.css", 30},
		{"a b/c.xhtml", "two.css", 15},
		{"a b/c.xhtml", "../a/one.css", 30},
	} {
		out, _, err := ConvertPart(t.Context(), partDoc(t, `<link rel="stylesheet" href="`+tc.href+`"><p>x</p>`), 10, Options{Resources: res}, Part{Path: tc.path, Shared: shared})
		if err != nil {
			t.Fatal(err)
		}
		if got := texts(out)[0].Size; got != tc.size {
			t.Errorf("%s from %s: text of %v points, want %v", tc.href, tc.path, got, tc.size)
		}
	}
}

func TestConvertPart_ReturnsWhereElementsLanded(t *testing.T) {
	out, anchors, err := ConvertPart(t.Context(), partDoc(t, `<h1 id="a">one</h1><p style="break-before: page"><a name="b">two</a></p>`), 10, Options{OmitOutline: true}, Part{Path: "c.xhtml", Shared: NewShared(testFonts(t)), Place: Place{Before: 7}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Pages) != 2 || anchors["a"].Page != 1 || anchors["b"].Page != 2 {
		t.Errorf("%d pages, anchors %+v", len(out.Pages), anchors)
	}
	if out.Outline != nil {
		t.Errorf("outline = %v", out.Outline)
	}
}

// countingFS counts how often each file is opened.
type countingFS struct {
	fs.FS
	opened map[string]int
}

func (c *countingFS) Open(name string) (fs.File, error) {
	c.opened[name]++
	return c.FS.Open(name)
}

func TestConvertPart_ReadsWhatIsSharedOnce(t *testing.T) {
	src := `<style>@font-face { font-family: F; src: url(f.ttf) } p { font-family: F }</style><link rel="stylesheet" href="s.css"><p>x</p><img src="a.png">`
	res := &countingFS{FS: fstest.MapFS{"f.ttf": {Data: testSerif()}, "s.css": {Data: []byte("p { color: red }")}, "a.png": {Data: redPNG(t, 40, 40)}}, opened: map[string]int{}}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 30})
	defer done()
	shared := NewShared(testFonts(t))
	var faces []*typeset.Face
	var held []int64
	for range 3 {
		before := mem.Passing()
		out, _, err := ConvertPart(ctx, partDoc(t, src), len(src), Options{Resources: res}, Part{Path: "c.xhtml", Shared: shared})
		if err != nil {
			t.Fatal(err)
		}
		mem.Release(mem.Passing() - before)
		held = append(held, mem.Held())
		faces = append(faces, texts(out)[0].Face)
	}
	for name, n := range res.opened {
		if n != 1 {
			t.Errorf("%s was read %d times", name, n)
		}
	}
	if faces[0].Key != faces[2].Key {
		t.Error("the parts draw in two faces")
	}
	if held[2] != held[0] {
		t.Errorf("what lasts is charged again: %v", held)
	}
}

func TestConvertPart_Errors(t *testing.T) {
	for _, tc := range []struct {
		scenario string
		doc      *dom.Node
		part     Part
		want     error
	}{
		{"no document", nil, Part{Path: "a", Shared: NewShared(testFonts(t))}, typeset.ErrInvalidOptions},
		{"no path", partDoc(t, "x"), Part{Shared: NewShared(testFonts(t))}, typeset.ErrInvalidOptions},
		{"nothing shared", partDoc(t, "x"), Part{Path: "a"}, typeset.ErrInvalidOptions},
		{"no fonts", partDoc(t, "x"), Part{Path: "a", Shared: NewShared(&text.Fonts{})}, text.ErrNoFonts},
	} {
		if _, _, err := ConvertPart(t.Context(), tc.doc, 1, Options{}, tc.part); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.scenario, err, tc.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := ConvertPart(ctx, partDoc(t, "x"), 1, Options{}, Part{Path: "a", Shared: NewShared(testFonts(t))}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
