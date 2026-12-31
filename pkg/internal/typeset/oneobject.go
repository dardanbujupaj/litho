package typeset

// OneObject reports content that paints one object: a path that fills or
// strokes, or an image, alone or in groups that move or clip it and
// composite it plainly. Constant alpha applied to it equals that alpha
// applied to a group of it. A path filled and stroked paints its stroke
// over its fill, and the glyphs of a text run can overlap: viewers
// composite each on its own.
//
// # Corpus evidence
//
//   - probe, html: poppler shows the overlap of the fill and the stroke of
//     one B operator at alpha 0.5 as (127, 63, 191), blue over red over
//     white, and two overlapping glyphs of one text object at alpha 0.5
//     as (63, 63, 255): neither as one object.
func OneObject(content []Fragment) bool {
	for len(content) == 1 {
		g, ok := content[0].(*Group)
		if !ok {
			switch v := content[0].(type) {
			case *Path:
				return v.Fill == nil || v.Stroke == nil
			case *Image:
				return true
			}
			return false
		}
		if g.Transparency != nil || g.Blend != BlendNormal {
			return false
		}
		content = g.Content
	}
	return false
}
