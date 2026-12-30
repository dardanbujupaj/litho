package cmap

import "unsafe"

// tableSlack is what a map takes for each byte its keys and values fill, at
// most: it grows by doubling and keeps an eighth of its slots free.
const tableSlack = 2

// entryBytes is what one entry of a table of source codes to Unicode strings
// takes beside the bytes of both: their headers and the slot's control byte.
const entryBytes = int64(2*unsafe.Sizeof("") + 1)

// RetainedBytes estimates the bytes c retains in memory: its mapping, the
// strict view and the codes after usecmap where it holds them, and its
// codespace ranges. It is an estimate for bounding a cache, not an exact count,
// and a text two tables share is charged to each.
func (c *CMap) RetainedBytes() int64 {
	n := int64(unsafe.Sizeof(*c))
	for _, table := range []map[string]string{c.Mapping, c.strict} {
		n += int64(len(table)) * tableSlack * entryBytes
		for code, uni := range table {
			n += int64(len(code) + len(uni))
		}
	}
	for code := range c.afterUse {
		n += tableSlack*entryBytes + int64(len(code))
	}
	for _, r := range c.CodeSpaceRanges {
		n += int64(unsafe.Sizeof(r)) + int64(len(r.Low)+len(r.High))
	}
	return n
}
