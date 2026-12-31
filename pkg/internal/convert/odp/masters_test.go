package odp

import "testing"

// TestMasterShapes checks that the pages of a master page hold its shapes
// once, read once, but for the pages that show them their own way: with
// another footer, over a background another automatic text color contrasts
// with.
func TestMasterShapes(t *testing.T) {
	const box = ` svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="2cm"`
	doc, _ := read(t, flat{
		auto: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>` +
			`<style:style style:name="dark" style:family="drawing-page"><style:drawing-page-properties draw:fill="solid" draw:fill-color="#000000"/></style:style>` +
			`<style:style style:name="gr" style:family="graphic"><style:graphic-properties draw:fill="none"/><style:text-properties style:use-window-font-color="true"/></style:style>`,
		master: `<style:master-page style:name="Default" style:page-layout-name="pm1">` +
			`<draw:frame draw:style-name="gr"` + box + `><draw:text-box><text:p>Logo</text:p></draw:text-box></draw:frame>` +
			`<draw:frame presentation:class="footer"` + box + `><draw:text-box><text:p><presentation:footer/></text:p></draw:text-box></draw:frame></style:master-page>`,
		body: `<presentation:footer-decl presentation:name="f1">One</presentation:footer-decl><presentation:footer-decl presentation:name="f2">Two</presentation:footer-decl>` +
			`<draw:page draw:master-page-name="Default" presentation:use-footer-name="f1"/>` +
			`<draw:page draw:master-page-name="Default" presentation:use-footer-name="f1"/>` +
			`<draw:page draw:master-page-name="Default" presentation:use-footer-name="f2"/>` +
			`<draw:page draw:master-page-name="Default" draw:style-name="dark" presentation:use-footer-name="f1"/>`,
	}.bytes())
	if len(doc.Slides) != 4 {
		t.Fatalf("%d slides, want 4", len(doc.Slides))
	}
	logo := func(i int) any { return doc.Slides[i].Shapes[0] }
	if logo(0) != logo(1) {
		t.Error("two pages that show their master page alike do not share its shapes")
	}
	for i, want := range []string{"One", "One", "Two", "One"} {
		if got := doc.Slides[i].Shapes[1].Text.Paragraphs[0].Runs[0].Text; got != want {
			t.Errorf("page %d shows the footer %q, want %q", i+1, got, want)
		}
	}
	light, dark := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Style.Color, doc.Slides[3].Shapes[0].Text.Paragraphs[0].Runs[0].Style.Color
	if light.R != 0 || dark.R != 1 {
		t.Errorf("automatic text is %v on white and %v on black", light, dark)
	}
}
