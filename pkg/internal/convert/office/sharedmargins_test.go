package office

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestSharedMargins(t *testing.T) {
	var s SharedMargins[int]
	if s.Get(1) != nil {
		t.Error("margins kept before any was laid out")
	}
	m := &LaidMargins{Links: []typeset.Link{{URI: "https://example.com/", Parent: &typeset.StructElem{Role: "Link", Alt: "a"}}}}
	for k := range 3 * maxSharedMargins {
		s.Keep(k, m)
		if s.Get(k) != m || len(s.laid) > maxSharedMargins {
			t.Fatalf("margins %d: kept %v, %d in all", k, s.Get(k) == m, len(s.laid))
		}
	}
	a, b := m.PageLinks(), m.PageLinks()
	if a[0].Parent == b[0].Parent || a[0].Parent == m.Links[0].Parent || a[0].Parent.Alt != "a" || a[0].URI != m.Links[0].URI {
		t.Errorf("links %+v and %+v of two pages, want an element each", a, b)
	}
	s.Reset()
	if len(s.laid) != 0 {
		t.Errorf("%d margins kept after a reset", len(s.laid))
	}
}
