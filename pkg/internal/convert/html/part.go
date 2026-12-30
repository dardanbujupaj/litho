package html

import (
	"context"
	"fmt"
	"net/url"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// MaxTreeDepth is the deepest element nesting of a document the converter
// follows: a tree passed to [ConvertPart] is no deeper.
const MaxTreeDepth = maxTreeDepth

// Part is the place of a document among those one conversion lays out one
// after the other, as the content documents of a book are: each is laid out
// alone, its style sheets applying to it alone, on pages of its own that
// follow those of the part before it.
type Part struct {
	// Path is the document's path in [Options.Resources], which its
	// relative URLs resolve against.
	Path string
	// Shared holds what the parts share.
	Shared *Shared
	// KeepMargins keeps the margins of the options on the pages whatever the
	// @page rules of the document's own style sheets ask; those of
	// [Options.UserStylesheets] apply.
	KeepMargins bool
	// Late, when set, takes what the margins of the part's pages show, to
	// draw once the page count of the whole is known ([Options.CanCountLate]).
	Late *Late
	Place
}

// Place is where a document stands among those one conversion lays out one
// after the other, each on pages of its own.
type Place struct {
	// Title is the title of the whole, which string(document-title) shows
	// in place of the part's own, "" for a whole without one.
	Title string
	// Before is the number of pages ahead of the document's first one. It
	// decides whether that page is a left or a right one, and what page of
	// the whole a band shows on. It does not move the page counter, which
	// [Options.PageCounterStart] starts.
	Before int
	// Pages is the page count of the whole, which the pages counter shows
	// and a band's terms count to; 0, while no one knows it, counts the
	// pages up to the end of the part.
	Pages int
}

// url returns the URL the part's document resolves its references against.
func (p *Part) url() string {
	return rootPrefix + (&url.URL{Path: p.Path}).EscapedPath()
}

// at returns the place in the whole of the page of index, one of the pages
// of the document at p, and the page count of the whole; a nil p is the
// whole.
func (p *Place) at(index, pages int) (at, whole int) {
	if p == nil {
		return index, pages
	}
	return p.Before + index, p.Before + pages + p.after(pages)
}

// after returns how many pages of the whole follow the document at p, which
// has pages, 0 for a nil p and a whole whose page count is not known.
func (p *Place) after(pages int) int {
	if p == nil {
		return 0
	}
	return max(p.Pages-p.Before-pages, 0)
}

// pagesBefore returns the pages ahead of the document's first one.
func (o Options) pagesBefore() int {
	if o.place == nil {
		return 0
	}
	return o.place.Before
}

// Shared holds what the parts of a document read once for all of them: the
// linked style sheets, the faces of the @font-face rules, the pictures. A
// face or a picture that several parts draw is one object of the file. It
// serves one conversion, whose parts are laid out one at a time.
type Shared struct {
	index   *text.Fonts
	account *resourceAccount
	sheets  map[sheetKey]*css.Stylesheet
	fonts   fontCache
}

// sheetKey names a linked style sheet as a part applies it.
type sheetKey struct {
	url, media string
	quirks     bool
	svg        bool
}

// NewShared returns a Shared for the parts of one conversion, which draw
// their text in the faces fonts indexed.
func NewShared(fonts *text.Fonts) *Shared {
	s := &Shared{
		index:   fonts.ForConversion(),
		account: newResourceAccount(),
		sheets:  map[sheetKey]*css.Stylesheet{},
		fonts:   fontCache{programs: map[string]programResult{}, faces: map[string]*text.Face{}},
	}
	s.account.lasting = true
	return s
}

// sheet returns the style sheet s holds under key, nil for none.
func (s *Shared) sheet(key sheetKey) *css.Stylesheet {
	if s == nil {
		return nil
	}
	return s.sheets[key]
}

// endPart drops what s holds that only the part laid out last used: an SVG
// picture and a formula are drawn again by each part that shows them.
func (s *Shared) endPart() {
	s.account.mu.Lock()
	defer s.account.mu.Unlock()
	for u, r := range s.account.pictures {
		if r.pic != nil && r.pic.Source == nil {
			delete(s.account.pictures, u)
		}
	}
}

// ConvertPart lays the parsed document doc out as part, and returns it with
// where each of its elements that has an id, or an anchor a name, landed: at
// the top of what it draws, its pages counted from the part's first.
//
// It is [Convert] but for the source, which the caller parsed, at most
// [MaxTreeDepth] elements deep, from size bytes. The document is in no-quirks
// mode (HTML Standard, 13.2.6.4.1: a DOCTYPE decides the mode of a document
// in the HTML syntax alone), and doc is left as it is.
func ConvertPart(ctx context.Context, doc *dom.Node, size int, opts Options, part Part) (*typeset.Document, map[string]typeset.Dest, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if doc == nil || part.Shared == nil || part.Path == "" {
		return nil, nil, fmt.Errorf("%w: a part without a document, a path or what it shares", typeset.ErrInvalidOptions)
	}
	if part.Shared.index.Len() == 0 {
		return nil, nil, text.ErrNoFonts
	}
	o, err := opts.withDefaults()
	if err != nil {
		return nil, nil, err
	}
	ctx, o, done := requireResources(ctx, o)
	defer done()
	defer part.Shared.endPart()
	o.frames = newFrameSet(part.Shared.index, layout.Layout)
	o.account = part.Shared.account
	o.part, o.place = &part, &part.Place
	o.mode = css.NoQuirks
	out, anchors, err := convertTree(ctx, doc, size, part.Shared.index, o, layout.Layout)
	if failure := resourceFailure(ctx); failure != nil {
		return nil, nil, failure
	}
	return out, anchors, err
}
