package html

import (
	"strings"
	"unicode"

	"golang.org/x/text/encoding/charmap"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
)

// text returns the nodes that draw s in the style st: one, or, under
// [Inset.Symbols], for a text in a symbol font, the characters the codes of
// that font draw. Such a font holds no letters: the bullets of a list Outlook
// writes are a "§" in Wingdings and a "·" in Symbol. Its codes from 0x80 to
// 0x9F are the characters windows-1252 has there, as Outlook writes them. A
// no-break space is one, between nodes of its own: the lists indent with it.
func (b *builder) text(st *css.Style, s string) []*layout.Node {
	node := func(s string) *layout.Node { return &layout.Node{Kind: layout.Text, Style: st, Text: s} }
	if b.symbols == nil || len(st.FontFamilies) == 0 || !symbolfont.Recodes(st.FontFamilies[0]) {
		return []*layout.Node{node(s)}
	}
	var out []*layout.Node
	for s != "" {
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end == 0 {
			if end = strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) }); end < 0 {
				end = len(s)
			}
			out = append(out, node(s[:end]))
			s = s[end:]
			continue
		}
		if end < 0 {
			end = len(s)
		}
		tn := node(strings.Map(func(r rune) rune {
			if c, ok := charmap.Windows1252.EncodeRune(r); ok {
				return rune(c)
			}
			return r
		}, s[:end]))
		office.SymbolNode(tn, b.symbolFonts, symbolfont.RuleWord, b.symbols)
		out = append(out, tn)
		s = s[end:]
	}
	return out
}
