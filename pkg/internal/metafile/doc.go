// Package metafile draws Windows metafiles, the EMF ([MS-EMF]) and WMF
// ([MS-WMF]) pictures Office and LibreOffice documents hold, or that are
// files of their own ([Options.Standalone]), as vector fragments of
// package typeset: paths stay paths and text stays text, shaped in the
// conversion's fonts.
//
// One device-context model ([MS-EMF] 3.1, [MS-WMF] 3.1.5) serves both
// formats: the 32-bit records of an EMF and the 16-bit records of a WMF
// are two readers over it. A WMF that carries an EMF in its comment
// records ([MS-WMF] 2.3.6.2) draws that EMF, as LibreOffice and Word do.
//
// The records drawn are the ones Office pictures use: the header and its
// frame, the mapping modes, window, viewport and world transforms, pens
// and brushes (solid, hatched, pattern), palettes and fonts in the object
// table, lines,
// polylines, polygons, poly-polygons, rectangles, ellipses, arcs, chords,
// pies, rounded rectangles, Bézier curves, paths, text, device-independent
// bitmaps under the common raster operations, gradient fills, and clipping
// by rectangles, regions and paths with the saved device contexts. EMF+
// records ([MS-EMFPLUS]) are not read: a dual file draws through its EMF
// records, which carry the same picture. A file with EMF+ records alone
// draws nothing, and one whose EMF records do not repeat them draws those
// EMF records, each with a warning.
//
// Every length, count and offset a record states is checked against the
// bytes present. The object table, bitmap pixels and the length of a text
// are capped; path points, fragments, saved contexts and long texts are
// charged to the conversion's memory budget. A malformed record ends the
// picture with a warning, keeping what was drawn before it. Some are left
// out alone: a text record, a WMF region or polygon of a negative count,
// and a gradient's shape whose vertex is not there.
//
// A record that is not drawn, or not as it asks, leaves a warning. The
// exception is a bitmap or pattern combined with what lies beneath it by
// AND, OR or XOR, which a blend mode stands for: the two agree where
// either is black or white, and are close elsewhere.
package metafile
