package pdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_StrokeOutlinePastTheMemory checks, in each format that draws a
// line, or its shadow, as the outline of its stroke, that a line of millions of dashes fails the
// conversion and names the memory limit, rather than leave the page without a
// word, and that a line of fewer dashes converts.
func TestConvert_StrokeOutlinePastTheMemory(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)

	// A line 0.01 points wide and 648 points long: its dashes and gaps are DASH
	// thousandths of a percent of the width.
	const (
		dash     = `<a:custDash><a:ds d="DASH" sp="DASH"/></a:custDash>`
		gradient = `<a:ln w="127"><a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill>` + dash + `</a:ln>`
		shadow   = `<a:noFill/><a:ln w="127"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>` + dash + `</a:ln>` +
			`<a:effectLst><a:outerShdw blurRad="0" dist="38100" dir="2700000"><a:srgbClr val="000000"/></a:outerShdw></a:effectLst>`
		line = `<a:xfrm><a:off x="0" y="0"/><a:ext cx="8229600" cy="12700"/></a:xfrm><a:prstGeom prst="line"><a:avLst/></a:prstGeom>`
		svg  = `<svg xmlns="http://www.w3.org/2000/svg" width="648" height="10"><linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>` +
			`<path d="M0 0L648 5" stroke="url(#g)" stroke-width="0.01" stroke-dasharray="SVGDASH"/></svg>`
	)
	word := func(props string) string {
		return `<w:p><w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing">` +
			`<wp:extent cx="8229600" cy="12700"/><wp:docPr id="1" name="Line"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
			`<a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:cNvSpPr/><wps:spPr>` + line + props + `</wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	sheet := func(props string) string {
		return `<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
			`<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="8229600" cy="12700"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Line"/><xdr:cNvSpPr/></xdr:nvSpPr>` +
			`<xdr:spPr>` + line + props + `</xdr:spPr></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	}
	slide := func(props string) string {
		return `<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:cSld><p:spTree>` +
			`<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` +
			`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Line"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr>` + line + props + `</p:spPr></p:sp></p:spTree></p:cSld></p:sld>`
	}
	for name, conv := range map[string]func(dashes *strings.Replacer, o ConvertOption) *Conversion{
		"html": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromHTML(strings.NewReader(d.Replace("<!DOCTYPE html>"+svg)), WithConvertFontDirs(dir), o)
		},
		"docx": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromDOCX(bytes.NewReader(wordDOCX(t, d.Replace(word(gradient)))), WithConvertFontDirs(dir), o)
		},
		"docx shadow": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromDOCX(bytes.NewReader(wordDOCX(t, d.Replace(word(shadow)))), WithConvertFontDirs(dir), o)
		},
		"xlsx": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromXLSX(bytes.NewReader(withPictureParts(t, pictureXLSX(t, nil), map[string]string{"xl/drawings/drawing1.xml": d.Replace(sheet(gradient))})), WithConvertFontDirs(dir), o)
		},
		"xlsx shadow": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromXLSX(bytes.NewReader(withPictureParts(t, pictureXLSX(t, nil), map[string]string{"xl/drawings/drawing1.xml": d.Replace(sheet(shadow))})), WithConvertFontDirs(dir), o)
		},
		"pptx": func(d *strings.Replacer, o ConvertOption) *Conversion {
			return FromPPTX(bytes.NewReader(withPictureParts(t, testPPTX(t), map[string]string{"ppt/slides/slide1.xml": d.Replace(slide(gradient))})), WithConvertFontDirs(dir), o)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			limited := WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 64 << 20})
			var out bytes.Buffer
			if rep, err := conv(strings.NewReplacer("SVGDASH", "0.1", "DASH", "1000000"), limited).WriteTo(t.Context(), &out); err != nil || len(rep.Warnings) > 0 {
				t.Errorf("few dashes: %+v, %v", rep, err)
			}
			_, err := conv(strings.NewReplacer("SVGDASH", "0.0001", "DASH", "1000"), limited).WriteTo(t.Context(), &out)
			var limit *LimitError
			if !errors.As(err, &limit) || limit.Field != "MaxConvertMemoryBytes" || !errors.Is(err, ErrConvertMemoryBudget) {
				t.Errorf("millions of dashes: %v, want the memory limit", err)
			}
		})
	}
}
