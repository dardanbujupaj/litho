package ooxml

import (
	"testing"
)

// TestParseXML_KeepsAPartNamedManyTimes checks that a part asked for again
// and again is parsed twice at most, once for each set of namespaces the
// callers understand.
func TestParseXML_KeepsAPartNamedManyTimes(t *testing.T) {
	t.Parallel()
	files := minimalPackage()
	files["word/part.xml"] = "<a><b/><c/></a>"
	p, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	parse := func(understood ...string) *Element {
		root, err := p.ParseXML(t.Context(), "word/part.xml", understood)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	parse()
	second := parse()
	read := *p.elements
	for range 3 {
		if parse() != second {
			t.Error("the part is not the tree of its second parse")
		}
	}
	if *p.elements != read {
		t.Errorf("%d elements parsed again", *p.elements-read)
	}
	if parse("urn:x") == second {
		t.Error("a caller that understands more got the same tree")
	}
}

// TestRecolorFonts_LeavesTheTreeItReads checks that the font references take
// the colour in a copy, which shares what holds none.
func TestRecolorFonts_LeavesTheTreeItReads(t *testing.T) {
	t.Parallel()
	ref := &Element{Space: NSA, Local: "fontRef"}
	plain := &Element{Space: NSA, Local: "off", Children: []*Element{{Local: "x"}}}
	root := &Element{Local: "drawing", Children: []*Element{plain, {Local: "style", Children: []*Element{ref}}}}
	color := &Element{Space: NSA, Local: "srgbClr"}
	got := recolorFonts(root, color)
	if ref.Children != nil {
		t.Error("the tree read is recolored")
	}
	if c := got.Children[1].Children[0].Children; len(c) != 1 || c[0] != color {
		t.Errorf("font reference holds %v, want the color", c)
	}
	if got.Children[0] != plain {
		t.Error("an element without a font reference is copied")
	}
	if recolorFonts(plain, color) != plain {
		t.Error("a tree without a font reference is copied")
	}
}
