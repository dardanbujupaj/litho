package epub

import (
	"strings"

	dom "golang.org/x/net/html"
)

// expandFences rewrites each mfenced element below root as the mrow MathML 3,
// 3.3.8.1 makes its equivalent: its fences and its separators each an mo. A
// book holds MathML 3 (EPUB 3.3, 6.1.4.1), and MathML Core, which the HTML
// converter draws, has no mfenced: the brackets of a matrix, or of the
// arguments of a function, would be lost without a word. The arguments stay
// in the mrow of the fences, not in one of their own, so that the tree gets no
// deeper.
func expandFences(root *dom.Node) {
	for _, n := range descendants(root, "mfenced") {
		if n.Namespace == "math" {
			expandFence(n)
		}
	}
}

func expandFence(n *dom.Node) {
	opening, closing, separators := "(", ")", ","
	kept := n.Attr[:0]
	for _, a := range n.Attr {
		switch {
		case a.Namespace == "" && a.Key == "open":
			opening = strings.TrimSpace(a.Val)
		case a.Namespace == "" && a.Key == "close":
			closing = strings.TrimSpace(a.Val)
		case a.Namespace == "" && a.Key == "separators":
			separators = a.Val
		default:
			kept = append(kept, a)
		}
	}
	n.Data, n.Attr = "mrow", kept
	seps := []rune(strings.Join(strings.Fields(separators), ""))
	args := 0
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		if k.Type != dom.ElementNode {
			continue
		}
		if args++; args > 1 && len(seps) > 0 {
			// The last separator repeats when they run out.
			n.InsertBefore(operator(string(seps[min(args-2, len(seps)-1)]), "separator", "infix"), k)
		}
	}
	if opening != "" {
		n.InsertBefore(operator(opening, "fence", "prefix"), n.FirstChild)
	}
	if closing != "" {
		n.AppendChild(operator(closing, "fence", "postfix"))
	}
}

// operator returns the mo element of the operator text, its attribute
// property true, in the given form (MathML 3, 3.2.5).
func operator(text, property, form string) *dom.Node {
	mo := &dom.Node{Type: dom.ElementNode, Data: "mo", Namespace: "math", Attr: []dom.Attribute{{Key: property, Val: "true"}, {Key: "form", Val: form}}}
	mo.AppendChild(&dom.Node{Type: dom.TextNode, Data: text})
	return mo
}
