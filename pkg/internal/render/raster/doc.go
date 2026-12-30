// Package raster turns device-space paths into anti-aliased coverage: it
// flattens Bézier curves, scan-converts the result under the nonzero or
// even-odd rule (ISO 32000-1, 8.5.3.3), intersects clips (8.5.4), and paints
// a solid colour through a coverage onto a canvas.
//
// Coverage is area coverage, computed per pixel row in horizontal bands: a
// fixed number to the row, split again at the vertices inside it. Each band
// adds the area of the spans between its edge crossings, measured at the
// band's middle. Between two vertices an edge is straight, so where no edges
// cross, the area summed along a row is exact whatever the angles. One pixel's
// share of a band is approximate where an edge crosses a side of the pixel
// inside the band, or two edges cross inside it (a self-intersecting star);
// the error is at most the band height, itself at most a quarter of a pixel.
// A row is split at no more than maxRowVertexCuts edge ends, a vertex where two
// edges meet counting twice; a band holding a vertex past them is approximate
// within the same bound. In a row that more than
// maxSortedEdges edges cross, the ends at one height count once, a row with more
// heights than maxRowVertexCuts is split at those that stand out, and a crossing
// is placed to 1/128 of a pixel.
//
// No path is too dense to draw. One of more than maxHeldSegments segments is not
// held flattened: it is read again for each strip of rows ([Stream]), so the time
// follows the edges and the rows each crosses, and the memory the path and the
// raster the caller holds.
//
// Curves are flattened first, so their coverage is that of the flattened
// polygon, which stays within [FillTolerance] of the curve unless the curve
// has parts outside the raster and would need more than maxCurveSegments
// segments: those parts are straight.
//
// [Shape.SampleIn] measures no area: it marks each pixel 0 or 1 by testing one
// sample cell of it.
//
// The package keeps no mutable global state. Its functions are safe for
// concurrent use while nothing modifies their inputs, [PaintSolid] on distinct
// canvases. A [Shape] is safe for concurrent use; a [Coverage] is plain data,
// safe for concurrent reads while nothing writes it.
package raster
