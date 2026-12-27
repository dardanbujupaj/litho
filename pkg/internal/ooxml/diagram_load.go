package ooxml

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxDiagramShapes caps the shapes one SmartArt drawing draws. Anti-DoS
// guard, not spec-mandated: a diagram holds a shape or two per data point,
// and Office's diagrams stay under a few hundred points.
const MaxDiagramShapes = 4096

// LoadedDiagram is a SmartArt diagram as its parts hold it: its data
// model, layout definition, quick style and colours, and the root of the
// first drawing Office saved for it that holds a shape (MS-ODRAWXML, 2.4:
// the dsp:drawing the data model's dsp:dataModelExt names), nil for none.
// DataPart and SavedPart are the parts whose relationships name the
// pictures of the data model's shapes and of the saved drawing's.
type LoadedDiagram struct {
	*Diagram
	Saved               *Element
	DataPart, SavedPart string
}

// LoadDiagram reads the SmartArt diagram the graphic data of a frame of
// part names (21.4.2.5 relIds), a part that is missing or does not parse
// left nil. The font references of a saved drawing take the last text
// colour of the colour definition's node0 label, as Office and Impress
// give them. understood are the namespaces the caller reads; fail receives
// each part that does not parse, as a message for a warning and the error.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf151818_SmartartThemeFontColor.xlsx saves the
//     font references of its white boxes as lt1: Excel prints their text
//     in node0's dk2.
func LoadDiagram(ctx context.Context, pkg *Package, part string, data *Element, understood []string, fail func(msg string, err error)) *LoadedDiagram {
	parse := func(id, what string) (*Element, string) {
		rel, ok := pkg.RelationshipByID(ctx, part, id)
		if !ok || rel.External || !pkg.Has(rel.Target) {
			return nil, ""
		}
		root, err := pkg.ParseXML(ctx, rel.Target, understood)
		if err != nil {
			// The diagram is drawn without the part: from its saved drawing,
			// or with the defaults the layout engine gives what is missing.
			fail(fmt.Sprintf("the SmartArt %s %s does not parse: %v", what, warn.Shown(rel.Target), err), err)
			return nil, ""
		}
		return root, rel.Target
	}
	ids := data.Child(NSDgm, "relIds")
	var roots [4]*Element
	out := &LoadedDiagram{}
	for i, name := range [4]string{"dm", "lo", "qs", "cs"} {
		if id, ok := ids.AttrNS(NSR, name); ok {
			var target string
			if roots[i], target = parse(id, "part"); i == 0 {
				out.DataPart = target
			}
		}
	}
	out.Diagram = ParseDiagram(roots[0], roots[1], roots[2], roots[3])
	for _, id := range out.Drawings {
		if root, target := parse(id, "drawing"); root.Find(NSDsp, "sp") != nil {
			if cd := out.Colors["node0"]; cd != nil && len(cd.TextFill) > 0 {
				recolorFonts(root, cd.TextFill[len(cd.TextFill)-1])
			}
			out.Saved, out.SavedPart = root, target
			break
		}
	}
	return out
}

// recolorFonts gives every font reference (20.1.4.2.10 fontRef) of the
// saved drawing under e the colour color. The parser holds the tree to
// [MaxDepth] levels, which bounds the walk.
func recolorFonts(e, color *Element) {
	for _, k := range e.Kids() {
		if k.Is(NSA, "fontRef") {
			k.Children = []*Element{color}
			continue
		}
		recolorFonts(k, color)
	}
}

// Backdrop returns the background and the outline the data model gives
// the whole diagram (21.4.3.1 bg, 21.4.3.10 whole) as a shape in the
// namespace space, nil for neither. A laid out diagram holds it already.
func (d *Diagram) Backdrop(space string) *Element {
	if !fillOrLine(d.Background) && !fillOrLine(d.Whole) {
		return nil
	}
	return (&DiagramShape{FillSpPr: d.Background, LineSpPr: d.Whole}).Element(space, "rect", true)
}
