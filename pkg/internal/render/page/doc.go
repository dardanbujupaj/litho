// Package page renders one PDF page into a [surface.Canvas]: it is the
// content-stream driver that joins the renderer's parts.
//
// [Render] maps the page's crop box, or the boundary [Options.Box] selects
// (ISO 32000-1, 14.11.2), to device space at a resolution, with its /Rotate
// and /UserUnit (7.7.3.3, Table 30), and walks the
// page's content with a [graphics.Machine] holding the graphics state.
// The driver itself handles what paints: path construction and painting
// (8.5.2, 8.5.3) through [raster] and [stroke], with strokes and rectangular
// fills adjusted to whole pixels (10.6.5), clipping (8.5.4) with true path
// masks, a rectangle widened to the device rows it touches as viewers clip
// one, and to its whole pixels for a glyph filled alone or a transparency
// group, such a glyph taking each pixel the other clipping paths reach whole
// or not at all, colour converted to sRGB by [colorconv] (8.6), images and
// inline images (8.9) through the image decoder and [imgpaint], shadings and
// shading patterns (8.7.4) through [shade], tiling patterns (8.7.3) whose
// cells it runs into tiles or over the painted area, and form XObjects (8.10)
// with their matrix, bounding box and resources. Content hidden by optional
// content (8.11) paints nothing, its clipping included as a viewer applies
// it. Over the content it draws the annotation appearances [annot.Collect]
// selects (12.5.5), for view or for print, building from its dictionary one
// the file lacks where ISO 32000-1 defines how.
//
// Text (9.4) is drawn glyph by glyph through [glyph]: each outline under the
// text rendering matrix, the text position advancing by the widths the font
// declares (9.4.4), in every rendering mode of 9.3.6, the clipping modes
// adding the outlines to the clip at ET. A Type 3 glyph runs its description
// (9.6.5), its colours its own after d0 and the fill colour's after d1. A
// font the document does not embed draws with a program [Options.Fonts]
// supplies, or as placeholder boxes, counted in the [Report].
//
// Transparency (11) goes through one sink: every painting, fills, strokes,
// glyphs, images, image masks, shadings, pattern cells and the forms of
// annotation appearances, is an element composited into the transparency
// group being painted by [blend], with the blend mode, constant alpha, alpha
// source flag and soft mask of the graphics state. The page is the root
// group (11.4.7), a form XObject with a transparency /Group paints into a
// group of its own (11.6.6), isolated or knockout as it says, and a soft
// mask's group renders into a mask (11.6.5.2). With TK true the glyphs of a
// text object composite as one element (9.3.8). An element that blends with
// Normal and no soft mask, in a group that lets it, is painted straight onto
// the group's colour, and a group that would composite exactly as its
// content painted into its parent gets no raster of its own, so opaque
// content costs no raster beyond the page's. A group blends in the grey or
// CMYK space its /CS names (11.3.4) when its content paints with
// transparency, or, for the page group, when [Options.GroupSpace] asks,
// through [blend.Space]: a colour of that space, or one that
// space converts from by the device formulas of 10.3, keeps its components,
// any other arrives through its sRGB, and the page leaves in sRGB. RGB
// spaces blend in sRGB. [Options.CMYK] draws the page for a CMYK device
// instead: the page group blends in the device's CMYK whatever its /CS
// names, and the page leaves as inks ([Result.CMYK]). [Options.Overprint]
// composites the page in DeviceCMYK too and simulates overprinting (8.6.7).
// [RenderGroup] returns the page group in its blending space rather than the
// sRGB canvas.
//
// The [Report] counts what does not draw as the file says: annotations with no
// appearance stream that litho cannot build, stale widget appearances,
// placeholder and unreadable glyphs, constructs the file damages, which are
// skipped, transparency whose rasters would pass the render pixel budget, soft
// masks drawn coarse and images drawn from a reduced reading.
//
// Every allocation sized by the page is held to the render pixel budget, and
// the work of one render, its operators and the pixels they paint, to that of
// [maxRenderOperators] operators, more in proportion to a
// [models.Limits.MaxRenderPixels] above its default; ctx is checked every
// [opsPerContextCheck] operators.
//
// [Render] reads the document only, so calls may run concurrently on one
// document. What calls share, an [Options.Shared] or an [Options.Pool], is
// safe for concurrent use.
package page
