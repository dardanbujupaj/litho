package pptx

import (
	"image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestObject_DrawnByItsPicture draws an OLE object by its p:pic over the
// picture's fill and under its line (ECMA-376 Part 1, 19.3.2.4 oleObj),
// else by the picture of the shape its spid names in the slide's legacy
// VML drawing by its id or, beside a name, its o:spid, in the colours that one
// changes, and leaves one without either out with a warning.
func TestObject_DrawnByItsPicture(t *testing.T) {
	t.Parallel()
	frame := func(name, ole string) string {
		return `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="2" name="` + name + `"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr>` +
			`<p:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="635000"/></p:xfrm>` +
			`<a:graphic><a:graphicData uri="` + uriOLE + `">` + ole + `</a:graphicData></a:graphic></p:graphicFrame>`
	}
	const relationships = `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + tRelImage + `" Target="../media/image1.png"/></Relationships>`
	doc, warnings := readDeck(t, testDeck{
		slides: []testSlide{{
			tree: frame("Pic", `<p:oleObj><p:embed/><p:pic><p:nvPicPr><p:cNvPr id="0" name=""/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/><a:stretch><a:fillRect/></a:stretch></p:blipFill>`+
				`<p:spPr><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="FFFF00"/></a:solidFill><a:ln w="15875"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln></p:spPr></p:pic></p:oleObj>`) +
				frame("Legacy", `<p:oleObj spid="_x0000_s1026"><p:link/></p:oleObj>`) +
				frame("Named", `<p:oleObj spid="_x0000_s1027"><p:embed/></p:oleObj>`) +
				frame("Nothing", `<p:oleObj spid="_x0000_s9999"><p:link/></p:oleObj>`),
			rels: `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/><Relationship Id="rIdV" Type="` + relVMLDrawing + `" Target="../drawings/vmlDrawing1.vml"/>`,
		}},
		parts: map[string]string{
			"ppt/media/image1.png": pngBytes(t),
			"ppt/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:p="urn:schemas-microsoft-com:office:powerpoint"><v:shapetype id="_x0000_t75" filled="f" stroked="f"/>` +
				`<v:shape id="_x0000_s1026" type="#_x0000_t75" filled="t" fillcolor="red"><v:imagedata o:relid="rId1" o:title="Linked"/></v:shape>` +
				`<v:shape id="Object_x0020_6" o:spid="_x0000_s1027" type="#_x0000_t75"><v:imagedata o:relid="rId1" o:title=""/><p:recolorinfo recolorstate="t" numcolors="1"><p:recolorinfoentry tocolor="schemeText" fromcolor="rgb(255,0,0)"/></p:recolorinfo></v:shape></xml>`,
			"ppt/drawings/_rels/vmlDrawing1.vml.rels": relationships,
		},
	})
	shapes := doc.Slides[0].Shapes
	if s := shapeNamed(shapes, "Pic"); s == nil || s.Picture == nil || s.Fill.Kind != slides.FillSolid || s.Line.Width != 1.25 {
		t.Errorf("object with a picture %+v, want it filled in a 1.25 point line", s)
	}
	s := shapeNamed(shapes, "Legacy")
	if s == nil || s.Picture == nil || s.Alt != "Linked" {
		t.Fatalf("object of the legacy drawing %+v, want its picture", s)
	}
	if frags := s.Picture.Vector(t.Context(), typeset.Rect{Width: 100, Height: 50}); len(frags) != 2 {
		t.Errorf("it paints %d fragments, want its fill and its image", len(frags))
	}
	if s := shapeNamed(shapes, "Named"); s == nil || s.Picture == nil {
		t.Errorf("object whose shape has a name %+v, want its picture", s)
	} else if src, err := s.Picture.Source.Decode(t.Context()); err != nil {
		t.Error(err)
	} else if c := typeset.NRGBAAt(src, 0, 0); c != (color.NRGBA{A: 255}) {
		t.Errorf("its red pixels print %v, want the black its p:recolorinfo gives them", c)
	}
	if shapeNamed(shapes, "Nothing") != nil || len(warnings) != 1 {
		t.Errorf("warnings %v, want one of the object without a picture", warnings)
	}
}
