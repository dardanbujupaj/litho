// Package surface holds the raster targets the renderer draws into: a
// premultiplied RGBA [Canvas], a premultiplied [Plane] of one to four colour
// channels, and an alpha [Mask] for coverage and clipping. It also holds
// [Pool], which reuses the pixel buffers of planes, and [Opacity], the
// constant alpha of a paint.
//
// The constructors of the three rasters bound them by a pixel budget the
// caller passes, so a page whose size or resolution comes from the file cannot
// allocate without limit. No raster is safe for concurrent writes; rasters
// that share no pixels may be used from distinct goroutines. A [Pool] is safe
// for concurrent use.
package surface
