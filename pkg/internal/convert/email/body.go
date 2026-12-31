package email

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	mail "github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// bodyStyle is the user style sheet of a body: what a mail application gives
// a message that styles nothing. The message's own styles win over it.
//
// The root has a background of its own, so that the body's ends with its
// content, as in a mail application, and does not fill the last page (CSS
// 2.1, 14.2). The tables and boxes in a centred cell are centred, as the
// HTML Standard, 15.3.3 aligns the descendants of an align attribute, on
// which the layout of most newsletters rests: the HTML converter centres
// their text alone. The text of such a table starts where a line does, as
// browsers reset the alignment the attribute gives, unlike a text-align.
const bodyStyle = `
html { background: #fff }
body { margin: 0; font-family: sans-serif; font-size: 10.5pt }
:is(center, [align=center]) > :is(table, div, center),
:is(center, [align=center]) > :is(div, center) > :is(table, div) { margin-left: auto; margin-right: auto }
[align=right] > :is(table, div) { margin-left: auto }
:is(center, [align=center], [align=right]) > table,
:is(center, [align=center]) > :is(div, center):not([style*=text-align i]) > table { text-align: start }
`

// textStyle is the style of the plain text of a body, in its own elements.
// The text is set in a monospaced font, as its columns were typed.
const textStyle = `
.litho-text { font: 10pt/1.35 monospace; text-align: start; overflow-wrap: anywhere }
.litho-text p { white-space: pre-wrap; margin: 0 0 1.35em; text-indent: 0 }
.litho-text blockquote { margin: 0 0 1.35em; padding: 0 0 0 7pt; border-left: 1.5pt solid #aaa; color: #444 }
.litho-text blockquote > :last-child { margin-bottom: 0 }
.litho-picture { margin: 0 0 12pt } .litho-picture img { max-width: 100% }
`

// maxQuoteDepth caps the bars of a quoted text: a reply to a reply twenty
// times over leaves little room beside them. A line quoted deeper prints the
// rest of its marks. Not spec-mandated.
const maxQuoteDepth = 12

// page is an HTML document being written, charged to the memory budget as it
// grows: a line of plain text may open and close many quotes.
type page struct {
	strings.Builder
	mem     *limits.Budget
	charged int64
}

// charge accounts what was written since the last call, twice as the builder
// makes room for more. It fails once the budget is spent.
func (p *page) charge() error {
	n := 2*int64(p.Len()) - p.charged
	if err := p.mem.Charge(n, "the body of the message"); err != nil {
		return err
	}
	p.charged += n
	return nil
}

// bodyHTML returns the HTML document of the body of m: its HTML as it is
// when that is all there is, and else a document of its sections in order,
// with what it charged to the budget of ctx for it.
func bodyHTML(ctx context.Context, m *mail.Message) (src string, charged int64, err error) {
	if len(m.Body) == 1 && m.Body[0].HTML != "" {
		// The mark says that the text is UTF-8, whatever its meta declares.
		return "\uFEFF" + m.Body[0].HTML, 0, nil
	}
	b := page{mem: limits.BudgetFrom(ctx)}
	b.WriteString("\uFEFF<!DOCTYPE html><html" + langAttr(m.Lang) + "><style>" + textStyle + "</style><body>")
	for _, s := range m.Body {
		switch {
		case s.HTML != "":
			part, err := fragment(ctx, s.HTML)
			if err != nil {
				return "", 0, err
			}
			b.WriteString(part)
		case s.Picture != "":
			fmt.Fprintf(&b, `<p class="litho-picture"><img src="%s" alt="%s"></p>`, html.EscapeString(s.Picture), html.EscapeString(s.Name))
		default:
			b.WriteString(`<div class="litho-text">`)
			if err := writeText(&b, s); err != nil {
				return "", 0, err
			}
			b.WriteString("</div>")
		}
		if err := b.charge(); err != nil {
			return "", 0, err
		}
	}
	return b.String(), b.charged, nil
}

// fragment returns src, one HTML document of several in a body, as a div that
// holds its style sheets and its body's content, with the look its body element
// gives that.
func fragment(ctx context.Context, src string) (string, error) {
	doc, err := htmlconv.ParseTree(ctx, src)
	if err != nil {
		return "", fmt.Errorf("reading a part of the body: %w", err)
	}
	var out bytes.Buffer
	div := &dom.Node{Type: dom.ElementNode, Data: "div", DataAtom: atom.Div}
	for root := doc.FirstChild; root != nil; root = root.NextSibling {
		if root.DataAtom != atom.Html {
			continue
		}
		div.Attr = bodyAttributes(root)
		for part := root.FirstChild; part != nil; part = part.NextSibling {
			for n := part.FirstChild; n != nil; {
				next := n.NextSibling
				if part.DataAtom != atom.Head || n.DataAtom == atom.Style || n.DataAtom == atom.Link {
					part.RemoveChild(n)
					div.AppendChild(n)
				}
				n = next
			}
		}
	}
	if err := dom.Render(&out, div); err != nil {
		return "", fmt.Errorf("reading a part of the body: %w", err)
	}
	return out.String(), nil
}

// bodyAttributes returns the attributes that give a div the language, the
// direction, the classes and the style of the body of the document root: the
// element's own, or the root's for the first two.
func bodyAttributes(root *dom.Node) []dom.Attribute {
	var lang, dir, class, style, colors string
	read := func(n *dom.Node) {
		for _, a := range n.Attr {
			switch a.Key {
			case "lang":
				lang = a.Val
			case "dir":
				dir = a.Val
			case "class":
				class = a.Val
			case "style":
				style = a.Val
			case "bgcolor":
				colors += colorStyle("background-color", a.Val)
			case "text":
				colors += colorStyle("color", a.Val)
			}
		}
	}
	read(root)
	class, style, colors = "", "", ""
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		if n.DataAtom == atom.Body {
			read(n)
		}
	}
	var out []dom.Attribute
	for _, a := range []dom.Attribute{{Key: "lang", Val: lang}, {Key: "dir", Val: dir}, {Key: "class", Val: class}, {Key: "style", Val: colors + style}} {
		if a.Val != "" {
			out = append(out, a)
		}
	}
	return out
}

// colorStyle returns the declaration of property for v, the value of a color
// attribute, "" for one that is neither a name nor hexadecimal digits.
func colorStyle(property, v string) string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "#")
	hex := len(v) == 3 || len(v) == 6
	for i := range len(v) {
		if !isWordByte(v[i]) {
			return ""
		}
		hex = hex && strings.IndexByte("0123456789abcdefABCDEF", v[i]) >= 0
	}
	if v == "" {
		return ""
	}
	if hex {
		v = "#" + v
	}
	return property + ":" + v + ";"
}

// quoteLine is a line of a plain text: how deep it is quoted, and its text.
type quoteLine struct {
	depth int
	text  string
}

// writeText writes a plain text as paragraphs between its empty lines, in a
// quote for each level its lines start with ">", its URLs linked.
func writeText(b *page, s mail.Section) error {
	depth := 0
	open := false
	closeParagraph := func() {
		if open {
			b.WriteString("</p>")
			open = false
		}
	}
	level := func(n int) {
		for ; depth < n; depth++ {
			closeParagraph()
			b.WriteString("<blockquote>")
		}
		for ; depth > n; depth-- {
			closeParagraph()
			b.WriteString("</blockquote>")
		}
	}
	for l := range textLines(s) {
		if err := b.charge(); err != nil {
			return err
		}
		level(min(l.depth, maxQuoteDepth))
		if strings.TrimSpace(l.text) == "" {
			closeParagraph()
			continue
		}
		if l.depth > maxQuoteDepth {
			l.text = strings.Repeat(">", l.depth-maxQuoteDepth) + " " + l.text
		}
		if open {
			b.WriteByte('\n')
		} else {
			b.WriteString("<p>")
			open = true
		}
		writeLinked(b, l.text)
	}
	closeParagraph()
	level(0)
	return nil
}

// textLines yields the lines of s, those of a flowed text joined (RFC 3676,
// 4).
func textLines(s mail.Section) func(yield func(quoteLine) bool) {
	return func(yield func(quoteLine) bool) {
		var joined strings.Builder
		joining, depth := false, 0
		text := strings.ReplaceAll(s.Text, "\r\n", "\n")
		text = strings.TrimRight(strings.ReplaceAll(text, "\r", "\n"), "\n \t")
		for raw := range strings.SplitSeq(strings.TrimLeft(text, "\n"), "\n") {
			l := quoteOf(raw)
			if !s.Flowed {
				if !yield(l) {
					return
				}
				continue
			}
			// 4.4: a line starting with a space, ">" or "From " is stuffed
			// with one.
			if l.depth == 0 || strings.HasPrefix(l.text, " ") {
				l.text = strings.TrimPrefix(l.text, " ")
			}
			signature := l.text == "-- "
			if joining && (l.depth != depth || signature) {
				if !yield(quoteLine{depth, joined.String()}) {
					return
				}
				joined.Reset()
			}
			joining, depth = strings.HasSuffix(l.text, " ") && !signature, l.depth
			if joining && s.DelSp {
				l.text = l.text[:len(l.text)-1]
			}
			joined.WriteString(l.text)
			if !joining {
				if !yield(quoteLine{depth, joined.String()}) {
					return
				}
				joined.Reset()
			}
		}
		if joining {
			yield(quoteLine{depth, joined.String()})
		}
	}
}

// quoteOf reads the quote marks l starts with: ">" repeated, spaces between
// them or not, and one space after.
func quoteOf(l string) quoteLine {
	depth := 0
	rest := l
	for {
		t := strings.TrimPrefix(rest, " ")
		if depth == 0 {
			t = rest
		}
		if !strings.HasPrefix(t, ">") {
			break
		}
		depth++
		rest = t[1:]
	}
	if depth > 0 {
		rest = strings.TrimPrefix(rest, " ")
	}
	return quoteLine{depth, rest}
}

// writeLinked writes a line of text with its http and https URLs linked.
func writeLinked(b *page, s string) {
	for {
		i := strings.Index(s, "http")
		if i < 0 {
			break
		}
		if i > 0 && isWordByte(s[i-1]) || !strings.HasPrefix(s[i:], "http://") && !strings.HasPrefix(s[i:], "https://") {
			b.WriteString(html.EscapeString(s[:i+len("http")]))
			s = s[i+len("http"):]
			continue
		}
		n, ok := urlLength(s[i:])
		if !ok {
			b.WriteString(html.EscapeString(s[:i+n]))
			s = s[i+n:]
			continue
		}
		u := html.EscapeString(s[i : i+n])
		b.WriteString(html.EscapeString(s[:i]) + `<a href="` + u + `">` + u + "</a>")
		s = s[i+n:]
	}
	b.WriteString(html.EscapeString(s))
}

// urlLength returns the length of the URL s starts with: to the first space,
// quote or angle bracket, without the punctuation of the sentence around it. ok
// is false for one that does not read, whose length has that punctuation.
func urlLength(s string) (n int, ok bool) {
	n = strings.IndexFunc(s, func(c rune) bool {
		return c <= ' ' || c == '<' || c == '>' || c == '"' || c == '\u00A0' || c == '\uFFFD'
	})
	if n < 0 {
		n = len(s)
	}
	whole := n
	unopened := strings.Count(s[:n], ")") - strings.Count(s[:n], "(")
	for n > 0 {
		c := s[n-1]
		if strings.IndexByte(".,;:!?'*]}", c) < 0 && (c != ')' || unopened <= 0) {
			break
		}
		if c == ')' {
			unopened--
		}
		n--
	}
	if u, err := url.Parse(s[:n]); err != nil || u.Host == "" {
		return whole, false
	}
	return n, true
}

func isWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
