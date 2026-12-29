package writer

// expand is the tests' whole-image form of expandRow: the rows of indices
// mapped back to RGB samples, or nil when they are not rows of p or hold an
// index past the table.
func (p *indexedPalette) expand(samples []byte, rows int) []byte {
	rowBytes := packedRowBytes(p.width, p.bits)
	if len(samples) != rows*rowBytes { // fits int: rows*rowBytes <= height*width <= the sample count/3, checked in int64 (rowBytes <= width).
		return nil
	}
	rowSamples := p.width * rgbComponents
	out := make([]byte, rows*rowSamples) // fits int: rows*width*3 <= width*height*3 == sample count, checked in int64 by indexedForm
	for y := range rows {
		if !p.expandRow(out[y*rowSamples:(y+1)*rowSamples], samples[y*rowBytes:(y+1)*rowBytes]) {
			return nil
		}
	}
	return out
}
