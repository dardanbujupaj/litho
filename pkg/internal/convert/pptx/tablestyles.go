package pptx

import (
	"strconv"
	"strings"
)

// The IDs of the styles without colour: "No Style, No Grid" and "No
// Style, Table Grid".
const (
	idNoStyleNoGrid    = "{2D5ABB26-0587-4C30-8999-92F81FD0307C}"
	idNoStyleTableGrid = "{5940675A-B579-460E-94D1-54222C63F5DA}"
)

// builtinStyle is one of PowerPoint's built-in table styles: the family
// that shapes it and the scheme colour it is drawn in.
type builtinStyle struct {
	family func(color string) string
	color  string
}

// builtinStyles are the table styles PowerPoint ships and lets a table name
// without a definition in the presentation (ECMA-376 Part 1, 20.1.4.2.26
// tableStyleId), by ID.
var builtinStyles = map[string]builtinStyle{
	idNoStyleNoGrid:    {noGrid, ""},
	idNoStyleTableGrid: {tableGrid, "tx1"},

	"{3C2FFA5D-87B4-456A-9821-1D502468CF0F}": {themed1, "accent1"},
	"{284E427A-3D55-4303-BF80-6455036E1DE7}": {themed1, "accent2"},
	"{69C7853C-536D-4A76-A0AE-DD22124D55A5}": {themed1, "accent3"},
	"{775DCB02-9BB8-47FD-8907-85C794F793BA}": {themed1, "accent4"},
	"{35758FB7-9AC5-4552-8A53-C91805E547FA}": {themed1, "accent5"},
	"{08FB837D-C827-4EFA-A057-4D05807E0F7C}": {themed1, "accent6"},

	"{D113A9D2-9D6B-4929-AA2D-F23B5EE8CBE7}": {themed2, "accent1"},
	"{18603FDC-E32A-4AB5-989C-0864C3EAD2B8}": {themed2, "accent2"},
	"{306799F8-075E-4A3A-A7F6-7FBC6576F1A4}": {themed2, "accent3"},
	"{E269D01E-BC32-4049-B463-5C60D7B0CCD2}": {themed2, "accent4"},
	"{327F97BB-C833-4FB7-BDE5-3F7075034690}": {themed2, "accent5"},
	"{638B1855-1B75-4FBE-930C-398BA8C253C6}": {themed2, "accent6"},

	"{9D7B26C5-4107-4FEC-AEDC-1716B250A1EF}": {light1, "tx1"},
	"{3B4B98B0-60AC-42C2-AFA5-B58CD77FA1E5}": {light1, "accent1"},
	"{0E3FDE45-AF77-4B5C-9715-49D594BDF05E}": {light1, "accent2"},
	"{C083E6E3-FA7D-4D7B-A595-EF9225AFEA82}": {light1, "accent3"},
	"{D27102A9-8310-4765-A935-A1911B00CA55}": {light1, "accent4"},
	"{5FD0F851-EC5A-4D38-B0AD-8093EC10F338}": {light1, "accent5"},
	"{68D230F3-CF80-4859-8CE7-A43EE81993B5}": {light1, "accent6"},

	"{7E9639D4-E3E2-4D34-9284-5A2195B3D0D7}": {light2, "tx1"},
	"{69012ECD-51FC-41F1-AA8D-1B2483CD663E}": {light2, "accent1"},
	"{72833802-FEF1-4C79-8D5D-14CF1EAF98D9}": {light2, "accent2"},
	"{F2DE63D5-997A-4646-A377-4702673A728D}": {light2, "accent3"},
	"{17292A2E-F333-43FB-9621-5CBBE7FDCDCB}": {light2, "accent4"},
	"{5A111915-BE36-4E01-A7E5-04B1672EAD32}": {light2, "accent5"},
	"{912C8C85-51F0-491E-9774-3900AFEF0FD7}": {light2, "accent6"},

	"{616DA210-FB5B-4158-B5E0-FEB733F419BA}": {light3, "tx1"},
	"{BC89EF96-8CEA-46FF-86C4-4CE0E7609802}": {light3, "accent1"},
	"{5DA37D80-6434-44D0-A028-1B22A696006F}": {light3, "accent2"},
	"{8799B23B-EC83-4686-B30A-512413B5E67A}": {light3, "accent3"},
	"{ED083AE6-46FA-4A59-8FB0-9F97EB10719F}": {light3, "accent4"},
	"{BDBED569-4797-4DF1-A0F4-6AAB3CD982D8}": {light3, "accent5"},
	"{E8B1032C-EA38-4F05-BA0D-38AFFFC7BED3}": {light3, "accent6"},

	"{793D81CF-94F2-401A-BA57-92F5A7B2D0C5}": {medium1, "dk1"},
	"{B301B821-A1FF-4177-AEE7-76D212191A09}": {medium1, "accent1"},
	"{9DCAF9ED-07DC-4A11-8D7F-57B35C25682E}": {medium1, "accent2"},
	"{1FECB4D8-DB02-4DC6-A0A2-4F2EBAE1DC90}": {medium1, "accent3"},
	"{1E171933-4619-4E11-9A3F-F7608DF75F80}": {medium1, "accent4"},
	"{FABFCF23-3B69-468F-B69F-88F6DE6A72F2}": {medium1, "accent5"},
	"{10A1B5D5-9B99-4C35-A422-299274C87663}": {medium1, "accent6"},

	"{073A0DAA-6AF3-43AB-8588-CEC1D06C72B9}": {medium2, "dk1"},
	"{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}": {medium2, "accent1"},
	"{21E4AEA4-8DFA-4A89-87EB-49C32662AFE0}": {medium2, "accent2"},
	"{F5AB1C69-6EDB-4FF4-983F-18BD219EF322}": {medium2, "accent3"},
	"{00A15C55-8517-42AA-B614-E9B94910E393}": {medium2, "accent4"},
	"{7DF18680-E054-41AD-8BC1-D1AEF772440D}": {medium2, "accent5"},
	"{93296810-A885-4BE3-A3E7-6D5BEEA58F35}": {medium2, "accent6"},

	"{8EC20E35-A176-4012-BC5E-935CFFF8708E}": {medium3, "dk1"},
	"{6E25E649-3F16-4E02-A733-19D2CDBF48F0}": {medium3, "accent1"},
	"{85BE263C-DBD7-4A20-BB59-AAB30ACAA65A}": {medium3, "accent2"},
	"{EB344D84-9AFB-497E-A393-DC336BA19D2E}": {medium3, "accent3"},
	"{EB9631B5-78F2-41C9-869B-9F39066F8104}": {medium3, "accent4"},
	"{74C1A8A3-306A-4EB7-A6B1-4F7E0EB9C5D6}": {medium3, "accent5"},
	"{2A488322-F2BA-4B5B-9748-0D474271808F}": {medium3, "accent6"},

	"{D7AC3CCA-C797-4891-BE02-D94E43425B78}": {medium4, "dk1"},
	"{69CF1AB2-1976-4502-BF36-3FF5EA218861}": {medium4, "accent1"},
	"{8A107856-5554-42FB-B03E-39F5DBC370BA}": {medium4, "accent2"},
	"{0505E3EF-67EA-436B-97B2-0124C06EBD24}": {medium4, "accent3"},
	"{C4B1156A-380E-4F78-BDF5-A606A8083BF9}": {medium4, "accent4"},
	"{22838BEF-8BB2-4498-84A7-C5851F593DF1}": {medium4, "accent5"},
	"{16D9F66E-5EB9-4882-86FB-DCBF35E3C3E4}": {medium4, "accent6"},

	"{E8034E78-7F5D-4C2E-B375-FC64B27BC917}": {dark1, "dk1"},
	"{125E5076-3810-47DD-B79F-674D7AD40C01}": {dark1, "accent1"},
	"{37CE84F3-28C3-443E-9E96-99CF82512B78}": {dark1, "accent2"},
	"{D03447BB-5D67-496B-8E87-E561075AD55C}": {dark1, "accent3"},
	"{E929F9F4-4A8F-4326-A1B4-22849713DDAB}": {dark1, "accent4"},
	"{8FD4443E-F989-4FC4-A0C8-D5A2AF1F390B}": {dark1, "accent5"},
	"{AF606853-7671-496A-8E4F-DF71F8EC918B}": {dark1, "accent6"},

	"{5202B0CA-FC54-4496-8BCA-5EF66A818D29}": {dark2, "dk1"},
	"{0660B408-B3CF-4A94-85FC-2B1E0A45F4A2}": {dark2, "accent1"},
	"{91EBBBCC-DAD2-459C-BE2E-F6DE35CF9A28}": {dark2, "accent3"},
	"{46F890A9-2807-4EBB-B81D-B2AA78EC7F39}": {dark2, "accent5"},
}

// builtinTableStyleXML returns the a:tblStyle of a built-in style ID, as
// PowerPoint writes it into a presentation that defines it, false for an ID
// that is not built in.
//
// # Corpus evidence
//
//   - govdocs/pptx: 320/320163.pptx, two tables naming styles the file does
//     not define: "Medium Style 2 - Accent 1" prints its header in bold
//     light text on the accent with 1-point white rules, "Medium Style 1 -
//     Accent 2" its header in bold light text on the accent, every other row
//     a tint of it, and a line of the accent around the table and between
//     its rows.
func builtinTableStyleXML(id string) (string, bool) {
	id = strings.ToUpper(id)
	s, ok := builtinStyles[id]
	if !ok {
		return "", false
	}
	return `<a:tblStyle xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" styleId="` + id + `">` + s.family(s.color) + `</a:tblStyle>`, true
}

// The widths of the lines the built-in styles draw, in EMU.
const (
	thinLine   = 12700
	mediumLine = 25400
	thickLine  = 38100
	doubleLine = 50800
)

// boldText is the text of a part that only turns bold on.
const boldText = `<a:tcTxStyle b="on"/>`

// noFill leaves a cell or a border unpainted.
const noFill = `<a:noFill/>`

// stylePart returns a part of a table style (20.1.4.2.27 tblStyle): its
// text, its borders and its fill, each empty for none.
func stylePart(name, text, borders, fill string) string {
	return `<a:` + name + `>` + text + `<a:tcStyle><a:tcBdr>` + borders + `</a:tcBdr>` + fill + `</a:tcStyle></a:` + name + `>`
}

// styleText returns the text of a part in a scheme colour.
func styleText(color string, bold bool) string {
	b := ""
	if bold {
		b = ` b="on"`
	}
	return `<a:tcTxStyle` + b + `><a:fontRef idx="minor"/><a:schemeClr val="` + color + `"/></a:tcTxStyle>`
}

// styleFill returns a solid fill of a scheme colour, transformed by the
// element mod (tint, shade or alpha) of val thousandths of a percent when
// mod is not empty.
func styleFill(color, mod string, val int) string {
	return `<a:fill>` + solidColor(color, mod, val) + `</a:fill>`
}

// solidColor is [styleFill] without the a:fill around it.
func solidColor(color, mod string, val int) string {
	inner := ""
	if mod != "" {
		inner = `<a:` + mod + ` val="` + strconv.Itoa(val) + `"/>`
	}
	return `<a:solidFill><a:schemeClr val="` + color + `">` + inner + `</a:schemeClr></a:solidFill>`
}

// styleLine returns a border line of w EMU in a scheme colour, double for
// [doubleLine].
func styleLine(w int, color string) string {
	cmpd := "sng"
	if w == doubleLine {
		cmpd = "dbl"
	}
	return `<a:ln w="` + strconv.Itoa(w) + `" cmpd="` + cmpd + `">` + solidColor(color, "", 0) + `</a:ln>`
}

// themeLine returns a border drawn in the theme's line style idx, in a
// scheme colour.
func themeLine(idx int, color string) string {
	return `<a:lnRef idx="` + strconv.Itoa(idx) + `"><a:schemeClr val="` + color + `"/></a:lnRef>`
}

// noLine leaves a border undrawn.
const noLine = `<a:ln>` + noFill + `</a:ln>`

// styleBorders returns the borders of the sides named, separated by spaces,
// each drawn as line.
func styleBorders(sides, line string) string {
	var sb strings.Builder
	for _, s := range strings.Fields(sides) {
		sb.WriteString(`<a:` + s + `>` + line + `</a:` + s + `>`)
	}
	return sb.String()
}

// The sides of a table's cells a style draws together.
const (
	outerSides = "left right top bottom"
	innerSides = "insideH insideV"
)

// bands returns the first horizontal and vertical bands in a fill.
func bands(fill string) string {
	return stylePart("band1H", "", "", fill) + stylePart("band1V", "", "", fill)
}

// boldColumns returns the last and first columns, in bold.
func boldColumns() string {
	return stylePart("lastCol", boldText, "", "") + stylePart("firstCol", boldText, "", "")
}

func noGrid(string) string {
	return stylePart("wholeTbl", styleText("tx1", false), styleBorders(outerSides+" "+innerSides, noLine), `<a:fill>`+noFill+`</a:fill>`)
}

func tableGrid(c string) string {
	return stylePart("wholeTbl", styleText("tx1", false), styleBorders(outerSides+" "+innerSides, styleLine(thinLine, c)), `<a:fill>`+noFill+`</a:fill>`)
}

func themed1(c string) string {
	line := themeLine(1, c)
	none := `<a:fill>` + noFill + `</a:fill>`
	band := styleFill(c, "alpha", 40000)
	return `<a:tblBg><a:fillRef idx="2"><a:schemeClr val="` + c + `"/></a:fillRef><a:effectRef idx="1"><a:schemeClr val="` + c + `"/></a:effectRef></a:tblBg>` +
		stylePart("wholeTbl", styleText("dk1", false), styleBorders(outerSides+" "+innerSides, line), none) +
		stylePart("band1H", "", "", band) +
		stylePart("band1V", "", styleBorders("top bottom", line), band) +
		stylePart("lastCol", boldText, styleBorders("left", themeLine(2, c))+styleBorders("right top bottom insideH", line)+styleBorders("insideV", noLine), "") +
		stylePart("firstCol", boldText, styleBorders("left", line)+styleBorders("right", themeLine(2, c))+styleBorders("top bottom insideH", line)+styleBorders("insideV", noLine), "") +
		stylePart("lastRow", boldText, styleBorders("left right", line)+styleBorders("top bottom", themeLine(2, c))+styleBorders(innerSides, noLine), none) +
		stylePart("firstRow", styleText("lt1", true), styleBorders("left right top", line)+styleBorders("bottom", themeLine(2, "lt1"))+styleBorders(innerSides, noLine), styleFill(c, "", 0))
}

func themed2(c string) string {
	none := `<a:fill>` + noFill + `</a:fill>`
	edge := `<a:lnRef idx="1"><a:schemeClr val="` + c + `"><a:tint val="50000"/></a:schemeClr></a:lnRef>`
	return `<a:tblBg><a:fillRef idx="3"><a:schemeClr val="` + c + `"/></a:fillRef><a:effectRef idx="3"><a:schemeClr val="` + c + `"/></a:effectRef></a:tblBg>` +
		stylePart("wholeTbl", styleText("lt1", false), styleBorders(outerSides, edge)+styleBorders(innerSides, noLine), none) +
		bands(styleFill("lt1", "alpha", 20000)) +
		stylePart("lastCol", boldText, styleBorders("left", themeLine(2, "lt1")), "") +
		stylePart("firstCol", boldText, styleBorders("right", themeLine(2, "lt1")), "") +
		stylePart("lastRow", boldText, styleBorders("top", themeLine(2, "lt1")), none) +
		stylePart("seCell", "", styleBorders("left top", noLine), "") +
		stylePart("swCell", "", styleBorders("right top", noLine), "") +
		stylePart("firstRow", boldText, styleBorders("bottom", themeLine(3, "lt1")), none) +
		stylePart("neCell", "", styleBorders("bottom", noLine), "")
}

func light1(c string) string {
	none := `<a:fill>` + noFill + `</a:fill>`
	line := styleLine(thinLine, c)
	return stylePart("wholeTbl", styleText("tx1", false), styleBorders("left right", noLine)+styleBorders("top bottom", line)+styleBorders(innerSides, noLine), none) +
		bands(styleFill(c, "alpha", 20000)) +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", line), none) +
		stylePart("firstRow", boldText, styleBorders("bottom", line), none)
}

func light2(c string) string {
	line := themeLine(1, c)
	return stylePart("wholeTbl", styleText("tx1", false), styleBorders(outerSides, line)+styleBorders(innerSides, noLine), `<a:fill>`+noFill+`</a:fill>`) +
		stylePart("band1H", "", styleBorders("top bottom", line), "") +
		stylePart("band1V", "", styleBorders("left right", line), "") +
		stylePart("band2V", "", styleBorders("left right", line), "") +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(doubleLine, c)), "") +
		stylePart("firstRow", styleText("bg1", true), "", `<a:fillRef idx="1"><a:schemeClr val="`+c+`"/></a:fillRef>`)
}

func light3(c string) string {
	none := `<a:fill>` + noFill + `</a:fill>`
	return stylePart("wholeTbl", styleText("tx1", false), styleBorders(outerSides+" "+innerSides, styleLine(thinLine, c)), none) +
		bands(styleFill(c, "alpha", 20000)) +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(doubleLine, c)), none) +
		stylePart("firstRow", boldText, styleBorders("bottom", styleLine(mediumLine, c)), none)
}

func medium1(c string) string {
	light := styleFill("lt1", "", 0)
	return stylePart("wholeTbl", styleText("dk1", false), styleBorders(outerSides+" insideH", styleLine(thinLine, c))+styleBorders("insideV", noLine), light) +
		bands(styleFill(c, "tint", 20000)) +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(doubleLine, c)), light) +
		stylePart("firstRow", styleText("lt1", true), "", styleFill(c, "", 0))
}

func medium2(c string) string {
	text, fill, thick := styleText("lt1", true), styleFill(c, "", 0), styleLine(thickLine, "lt1")
	return stylePart("wholeTbl", styleText("dk1", false), styleBorders(outerSides+" "+innerSides, styleLine(thinLine, "lt1")), styleFill(c, "tint", 20000)) +
		bands(styleFill(c, "tint", 40000)) +
		stylePart("lastCol", text, "", fill) +
		stylePart("firstCol", text, "", fill) +
		stylePart("lastRow", text, styleBorders("top", thick), fill) +
		stylePart("firstRow", text, styleBorders("bottom", thick), fill)
}

func medium3(c string) string {
	light, text, fill, line := styleFill("lt1", "", 0), styleText("lt1", true), styleFill(c, "", 0), styleLine(mediumLine, "dk1")
	return stylePart("wholeTbl", styleText("dk1", false), styleBorders("left right", noLine)+styleBorders("top bottom", line)+styleBorders(innerSides, noLine), light) +
		bands(styleFill("dk1", "tint", 20000)) +
		stylePart("lastCol", text, "", fill) +
		stylePart("firstCol", text, "", fill) +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(doubleLine, "dk1")), light) +
		stylePart("seCell", styleText("dk1", true), "", "") +
		stylePart("swCell", styleText("dk1", true), "", "") +
		stylePart("firstRow", text, styleBorders("bottom", line), fill)
}

func medium4(c string) string {
	fill := styleFill(c, "tint", 20000)
	return stylePart("wholeTbl", styleText("dk1", false), styleBorders(outerSides+" "+innerSides, styleLine(thinLine, c)), fill) +
		bands(styleFill(c, "tint", 40000)) +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(mediumLine, c)), fill) +
		stylePart("firstRow", boldText, "", fill)
}

// dark1 shades an accent and tints the dark colour, which has no darker
// shade.
func dark1(c string) string {
	table, band, column, total := styleFill(c, "", 0), styleFill(c, "shade", 60000), styleFill(c, "shade", 60000), styleFill(c, "shade", 40000)
	if c == "dk1" {
		table, band, column = styleFill(c, "tint", 20000), styleFill(c, "tint", 40000), styleFill(c, "tint", 60000)
		total = column
	}
	line := styleLine(mediumLine, "lt1")
	return stylePart("wholeTbl", styleText("lt1", false), styleBorders(outerSides+" "+innerSides, noLine), table) +
		bands(band) +
		stylePart("lastCol", boldText, styleBorders("left", line), column) +
		stylePart("firstCol", boldText, styleBorders("right", line), column) +
		stylePart("lastRow", boldText, styleBorders("top", line), total) +
		stylePart("seCell", "", styleBorders("left", noLine), "") +
		stylePart("swCell", "", styleBorders("right", noLine), "") +
		stylePart("firstRow", boldText, styleBorders("bottom", line), styleFill("dk1", "", 0)) +
		stylePart("neCell", "", styleBorders("left", noLine), "") +
		stylePart("nwCell", "", styleBorders("right", noLine), "")
}

// dark2 heads a table of one accent in the next one.
func dark2(c string) string {
	head := map[string]string{"accent1": "accent2", "accent3": "accent4", "accent5": "accent6"}[c]
	if head == "" {
		head = c
	}
	fill := styleFill(c, "tint", 20000)
	return stylePart("wholeTbl", styleText("dk1", false), styleBorders(outerSides+" "+innerSides, noLine), fill) +
		bands(styleFill(c, "tint", 40000)) +
		boldColumns() +
		stylePart("lastRow", boldText, styleBorders("top", styleLine(doubleLine, "dk1")), fill) +
		stylePart("firstRow", styleText("lt1", true), "", styleFill(head, "", 0))
}
