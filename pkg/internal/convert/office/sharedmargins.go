package office

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// LaidMargins is what the margins of a page show, laid out.
type LaidMargins struct {
	// Content lies under the body and Front over it, read and never written.
	Content, Front []typeset.Fragment
	Links          []typeset.Link
	// Heights are those the header and the footer took.
	Heights [2]float64
}

// PageLinks returns a copy of the links for a page of its own: each takes a
// structure element of its own, which joins the tree with the page.
func (m *LaidMargins) PageLinks() []typeset.Link {
	return layout.ArtifactLinks(&typeset.Page{Links: slices.Clone(m.Links)})
}

// maxSharedMargins is how many laid out margins a [SharedMargins] keeps: the
// title, left and right pages of a few sections or master pages. Past them
// those of the pages before are laid out again when they come back.
const maxSharedMargins = 16

// SharedMargins keeps the margins laid out that the pages after may show
// again, by what decides them: K names the header and the footer, and where
// they lie on a page of what size. The margins that show something of their
// page, its number or its heading, are not kept. The zero value holds none.
type SharedMargins[K comparable] struct{ laid map[K]*LaidMargins }

// Get returns the margins kept for k, nil for none.
func (s *SharedMargins[K]) Get(k K) *LaidMargins { return s.laid[k] }

// Keep keeps m for the pages of k.
func (s *SharedMargins[K]) Keep(k K, m *LaidMargins) {
	if len(s.laid) >= maxSharedMargins {
		clear(s.laid)
	}
	if s.laid == nil {
		s.laid = map[K]*LaidMargins{}
	}
	s.laid[k] = m
}

// Reset forgets every margin kept: the body was placed again, which moves
// what the links lead to.
func (s *SharedMargins[K]) Reset() { s.laid = nil }
