package office

import (
	"slices"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// altText builds the text a Figure's alt repeats: its white space collapsed,
// charged against mem as it grows, since every box that holds another repeats
// what that one shows.
type altText struct {
	mem   *limits.Budget
	sb    strings.Builder
	space bool
	full  bool
}

// stackNodes is how many nodes a walk of a box holds before its stack
// leaves the goroutine's: more than a box or a paragraph usually has.
const stackNodes = 16

// add appends s.
func (a *altText) add(s string) {
	if a.full = a.full || !a.mem.Take(int64(len(s)), 1, "alternative text"); a.full {
		return
	}
	// Room for the text of s and the space before it at once, not rune by
	// rune. White space alone writes nothing and takes no room.
	if t := strings.TrimSpace(s); t != "" {
		a.sb.Grow(len(t) + 1)
	}
	for _, r := range s {
		if unicode.IsSpace(r) {
			a.space = true
			continue
		}
		if a.space && a.sb.Len() > 0 {
			a.sb.WriteByte(' ')
		}
		a.space = false
		a.sb.WriteRune(r)
	}
}

// part parts what is added next from what was added before.
func (a *altText) part() { a.space = true }

// ShownText returns the text of nodes, its white space collapsed and a
// space between blocks, charged against mem: the alt of a Figure that shows
// text, such as a text box. A text node
// with an ActualText reads as it, not as the characters it draws: a
// symbol font's codes drawn in OpenSymbol are private-use characters,
// which no Alt may hold (ISO 14289-2, 8.4.3). A replaced node reads as
// its Alt, what a reader is told of it: the string a WordArt draws as
// outlines, a picture's description; the Figure's Alt stands for all it
// encloses (ISO 32000-1, 14.9.3), so a picture's description must not be
// lost to it.
func ShownText(mem *limits.Budget, nodes []*layout.Node) string {
	out := altText{mem: mem}
	var buf [stackNodes]*layout.Node
	stack := append(buf[:0], nodes...)
	slices.Reverse(stack)
	for len(stack) > 0 && !out.full {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n == nil:
		case n.Kind == layout.Text && n.ActualText != "":
			out.add(n.ActualText)
		case n.Kind == layout.Text:
			out.add(n.Text)
		case n.Kind == layout.Replaced:
			if n.Alt != "" {
				// The text after it is another word: a caption beside
				// a picture reads apart from its description.
				out.part()
				out.add(n.Alt)
				out.part()
			}
		case n.Kind == layout.LineBreak:
			out.part()
		default:
			if n.Style != nil && n.Style.Display != css.Inline {
				out.part()
			}
			for i := len(n.Children) - 1; i >= 0; i-- {
				stack = append(stack, n.Children[i])
			}
		}
	}
	return out.sb.String()
}

// LinkedBox makes n, a box a hyperlink holds, a Figure when it is a Div:
// a Link holds inline content alone, never a paragraph (ISO 32000-2,
// 14.8.4.4.2; ISO 32005, Table 5), and the link stays on the whole box as
// drawn. The Figure keeps the Alt of n, and without one is described by
// the text it shows, charged against mem.
func LinkedBox(mem *limits.Budget, n *layout.Node) {
	if n.Role != "Div" {
		return
	}
	n.Role = "Figure"
	if n.Alt == "" {
		n.Alt = ShownText(mem, n.Children)
	}
}

// HasText reports whether nodes hold text other than white space: the text
// a box shows as text, which a reader reads in the box's structure. A
// replaced node, a picture or text drawn as outlines, holds none.
func HasText(nodes []*layout.Node) bool {
	var buf [stackNodes]*layout.Node
	stack := append(buf[:0], nodes...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case n == nil:
		case n.Kind == layout.Text:
			if strings.TrimSpace(n.Text) != "" || strings.TrimSpace(n.ActualText) != "" {
				return true
			}
		case n.Kind != layout.Replaced:
			stack = append(stack, n.Children...)
		}
	}
	return false
}

// Caption returns the texts parts, those of a caption or of the paragraphs a
// drawing shows, as the alt of the picture or the drawing: their white space
// collapsed, a space between two of them, charged against mem.
func Caption(mem *limits.Budget, parts ...string) string {
	out := altText{mem: mem}
	for _, p := range parts {
		out.part()
		out.add(p)
	}
	return out.sb.String()
}

// FigureSequence reports whether a caption numbered by the sequence name
// can caption a picture: any name but those an application gives the
// captions of other things, a table, an equation or text (Word's labels
// Table and Equation, LibreOffice's Table and Text), compared without
// case and surrounding white space. An empty name captions none. A Word
// SEQ field (ECMA-376 Part 1, 17.16.5, SEQ) and an OpenDocument
// text:sequence (ODF 1.3 Part 3, 7.4.13) name their sequence so.
func FigureSequence(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "table", "equation", "text":
		return false
	}
	return true
}
