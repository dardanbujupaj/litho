package xlsx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestObjects_DrawnByTheirPictures locks the embedded objects of a
// sheet's legacy drawing (ECMA-376 Part 4, 14.4.2.3 Pict): each prints as
// the picture its shape holds, over the shape's fill and under its
// outline, where its x:Anchor places it; one whose PrintObject is False
// does not print, and one without a picture is left out with a warning.
func TestObjects_DrawnByTheirPictures(t *testing.T) {
	t.Parallel()
	object := func(attrs, image, data string) string {
		return `<v:shape type="#_x0000_t75" ` + attrs + `>` + image + `<x:ClientData ObjectType="Pict"><x:Anchor>1, 10, 3, 2, 3, 40, 4, 18</x:Anchor>` + data + `</x:ClientData></v:shape>`
	}
	const image = `<v:imagedata o:relid="rId1" o:title="Report"/>`
	files := controlFiles(`<v:shapetype id="_x0000_t75" filled="f" stroked="f"/>` +
		object(`filled="t" fillcolor="window [65]" stroked="t" strokecolor="windowText [64]"`, image, "") +
		object("", image, "") +
		object("", image, `<x:PrintObject>False</x:PrintObject>`) +
		object("", "", ""))
	files["xl/drawings/_rels/vmlDrawing1.vml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`
	files["xl/media/image1.png"] = pngBytes(t)
	doc, warnings := readBytes(t, zipFiles(t, files))
	ds := doc.Sheets[0].Drawings
	if len(ds) != 2 {
		t.Fatalf("%d drawings, want the two objects that print a picture", len(ds))
	}
	if d := ds[0]; d.Alt != "Report" || d.From.Column != 1 || d.From.Row != 3 || d.To == nil || d.To.Column != 3 || d.To.Row != 4 {
		t.Errorf("object %q from %+v to %+v", d.Alt, d.From, d.To)
	}
	if len(warnings) != 1 || warnings[0].Code != warn.ContentUnsupported {
		t.Errorf("warnings %v, want one of the object without a picture", warnings)
	}
	count := func(i int) (paths, images int) {
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch f := f.(type) {
				case *typeset.Group:
					walk(f.Content)
				case *typeset.Path:
					paths++
				case *typeset.Image:
					images++
				}
			}
		}
		box := typeset.Rect{Width: 100, Height: 50}
		if p := ds[i].Picture; p.Vector != nil {
			walk(p.Vector(t.Context(), box))
		} else if p.Source != nil {
			images++
		}
		return paths, images
	}
	if p, i := count(0); p != 2 || i != 1 {
		t.Errorf("a filled and stroked object paints %d paths and %d images, want 2 and 1", p, i)
	}
	if p, i := count(1); p != 0 || i != 1 {
		t.Errorf("a bare object paints %d paths and %d images, want the image alone", p, i)
	}
}
