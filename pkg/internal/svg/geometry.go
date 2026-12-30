package svg

import (
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// geometryOf returns the value of the attribute key of the element n, styled
// st, "" for none: for a geometry property (SVG 2, 6.7), the last valid
// declaration of the cascade, the attribute counting as one. A value a
// declaration gives is a length, a number of user units or auto, and for d
// the path data of a path().
func geometryOf(n *html.Node, st *style, key string) string {
	if st == nil || st.geometry == nil || st.node != n || !css.SVGGeometry(n.Data, key) {
		return attrOf(n, key)
	}
	for _, dc := range slices.Backward(st.geometry) {
		switch dc.Property {
		case "all":
			return ""
		case key:
			if dc.Attribute && !dc.Substituted {
				if css.WideKeyword(dc.Value) {
					return ""
				}
				return dc.Value
			}
			if v, ok := geometryValue(dc); ok || dc.Substituted {
				return v
			}
		}
	}
	return ""
}

// geometryValue returns the value of the declaration dc of a geometry
// property, "" for the initial one, and whether it is valid.
func geometryValue(dc css.SVGDeclaration) (string, bool) {
	switch {
	case css.WideKeyword(dc.Value):
		return "", true
	case dc.Property == "d":
		if v, ok := pathProperty(dc.Value); ok || !dc.Attribute {
			return v, ok
		}
		return dc.Value, true
	case strings.EqualFold(dc.Value, "auto"):
		return dc.Value, true
	}
	_, ok := parseCSSLength(dc.Value)
	return dc.Value, ok
}

// pathProperty returns the path data of a d property, path() with a
// string or none, the latter as no data (SVG 2, 9.3.1).
func pathProperty(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "none") {
		return "", true
	}
	name, rest, ok := strings.Cut(v, "(")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "path") || !strings.HasSuffix(rest, ")") {
		return "", false
	}
	s := strings.TrimSpace(strings.TrimSuffix(rest, ")"))
	if len(s) < 2 || s[0] != s[len(s)-1] || s[0] != '"' && s[0] != '\'' {
		return "", false
	}
	return s[1 : len(s)-1], true
}
