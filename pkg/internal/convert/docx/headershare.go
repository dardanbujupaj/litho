package docx

import (
	"cmp"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// sectionGeometry is what of a section the content of a header or a footer
// is built and placed from: sections alike in it, naming the same part, show
// the same header.
type sectionGeometry struct {
	width, height, header, footer, gutter float64
	margin                                [4]float64
	asked                                 [4]bool
	cols                                  int
	colSpace, firstCol                    float64
}

// geometry returns the geometry of s.
func (s *section) geometry() sectionGeometry {
	return sectionGeometry{
		width: s.width, height: s.height, header: s.header, footer: s.footer, gutter: s.gutter,
		margin: s.margin, asked: s.asked,
		cols: s.cols, colSpace: s.colSpace, firstCol: s.columnWidth(),
	}
}

// bandKey names a header or footer part measured on the pages of a section
// ([pages.measure]).
type bandKey struct {
	at   sectionGeometry
	part string
	foot bool
}

// band is a header or footer measured: its height, and the areas of its
// drawings and tables the text keeps clear of.
type band struct {
	height float64
	areas  []layout.PageExclusion
}

// marginsKey names what the margins of a page show when no field of its
// header and footer reads the page: the parts, and where they are placed on a
// page of what size.
type marginsKey struct {
	head, foot                     sectionGeometry
	headPart, footPart             string
	width, height, left, textWidth float64
	headH, footH                   float64
}

// laidMargins is what the margins of a page show, laid out: the fragments, read
// and never written, the links, and the heights the header and the footer
// took.
type laidMargins struct {
	content []typeset.Fragment
	links   []typeset.Link
	heights [2]float64
}

// maxSharedMargins is how many laid out margins [pages] keeps for the pages
// after: the title, odd and even pages of a few sections. Past them the
// margins of the sections before are laid out again when they come back.
const maxSharedMargins = 16

// keepMargins keeps m for the pages of key, until the sections are placed
// again ([pages.place]), which moves what its links lead to.
func (p *pages) keepMargins(key marginsKey, m *laidMargins) {
	if len(p.shared) >= maxSharedMargins {
		clear(p.shared)
	}
	if p.shared == nil {
		p.shared = map[marginsKey]*laidMargins{}
	}
	p.shared[key] = m
}

// pageLinks returns a copy of links for a page of its own: each takes a
// structure element of its own, which joins the tree with the page.
func pageLinks(links []typeset.Link) []typeset.Link {
	return layout.ArtifactLinks(&typeset.Page{Links: slices.Clone(links)})
}

// sectionStarts is where the sections of a document of total pages start,
// found once for all its pages.
type sectionStarts struct {
	total int
	// starts holds the page each section numbers from: the one it starts on,
	// the next one for a continuous section, one past the document for a
	// section that landed on none.
	starts []int
	// from holds the least of the starts of each section and those after it,
	// and to the greatest of those of it and the ones before: both ascend.
	from, to []int
	// before holds the page number of the last page before each section.
	before []int
}

// sectionStarts returns where the sections start in a document of total
// pages.
func (p *pages) sectionStarts(total int) *sectionStarts {
	if p.starts != nil && p.starts.total == total {
		return p.starts
	}
	n := len(p.secs)
	ss := &sectionStarts{total: total, starts: make([]int, n), from: make([]int, n), to: make([]int, n), before: make([]int, n)}
	for i, s := range p.secs {
		st := s.start
		if st == 0 {
			st = total + 1
		}
		if s.host != nil {
			st++
		}
		ss.starts[i], ss.to[i] = st, st
		if i > 0 {
			ss.to[i] = max(st, ss.to[i-1])
			ss.before[i] = p.secs[i-1].firstNumber(ss.before[i-1]) + max(st-ss.starts[i-1], 0)
		}
	}
	for i := n - 1; i >= 0; i-- {
		ss.from[i] = ss.starts[i]
		if i < n-1 {
			ss.from[i] = min(ss.from[i], ss.from[i+1])
		}
	}
	p.starts = ss
	return ss
}

// firstNumber returns the number of the page before the first s numbers,
// number being that of the last page before s: a section goes on from it, or
// starts at its pgNumType start (17.6.12).
func (s *section) firstNumber(number int) int {
	if s.pageStart == nil {
		return number
	}
	number = *s.pageStart - 1
	if s.host != nil {
		// The page a continuous section starts on counts, though it shows
		// the number of the section before.
		number++
	}
	return number
}

// numbering returns the section owning page (1-based) and the page's
// number: a section owns the pages from the page it starts on, a
// continuous section from the next one; a section numbers its pages from
// its pgNumType start, else on from the previous section (17.6.12).
func (p *pages) numbering(page, total int) (*section, int) {
	ss := p.sectionStarts(total)
	owner := max(countUpTo(ss.from, page)-1, 0)
	s := p.secs[owner]
	return s, s.firstNumber(ss.before[owner]) + page - min(ss.starts[owner], page) + 1
}

// sectionPages returns the count of the pages of the section that owns
// page (1-based) in a document of total pages, as [pages.numbering]
// assigns pages to sections: what SECTIONPAGES shows (17.16.5.53).
func (p *pages) sectionPages(page, total int) int {
	ss := p.sectionStarts(total)
	first, last := 1, total
	next := countUpTo(ss.to, page)
	if next > 0 {
		first = ss.starts[next-1]
	}
	if next < len(ss.starts) {
		last = min(last, ss.starts[next]-1)
	}
	return max(last-first+1, 1)
}

// countUpTo returns how many of the ascending values are at most v.
func countUpTo(values []int, v int) int {
	n, _ := slices.BinarySearchFunc(values, v, func(x, v int) int {
		if x <= v {
			return -1
		}
		return cmp.Compare(x, v)
	})
	return n
}
