package xmldom

import (
	"encoding/xml"
	"testing"

	dom "golang.org/x/net/html"
)

// TestElement_Lang checks that xml:lang is the element's language whatever its
// lang attribute says and in whichever order they come, an empty one, which
// ends the language inherited (XML 1.0, 2.12), included.
func TestElement_Lang(t *testing.T) {
	plain := func(v string) xml.Attr { return xml.Attr{Name: xml.Name{Local: "lang"}, Value: v} }
	stated := func(v string) xml.Attr { return xml.Attr{Name: xml.Name{Space: nsXML, Local: "lang"}, Value: v} }
	for name, tc := range map[string]struct {
		attrs []xml.Attr
		want  string
		none  bool
	}{
		"none":            {none: true},
		"lang alone":      {attrs: []xml.Attr{plain("fr")}, want: "fr"},
		"xml:lang alone":  {attrs: []xml.Attr{stated("de")}, want: "de"},
		"xml:lang first":  {attrs: []xml.Attr{stated("de"), plain("fr")}, want: "de"},
		"xml:lang last":   {attrs: []xml.Attr{plain("fr"), stated("de")}, want: "de"},
		"empty alone":     {attrs: []xml.Attr{stated("")}},
		"empty, first":    {attrs: []xml.Attr{stated(""), plain("fr")}},
		"empty, last":     {attrs: []xml.Attr{plain("fr"), stated("")}},
		"empty lang kept": {attrs: []xml.Attr{plain("")}},
	} {
		n := Element(xml.StartElement{Name: xml.Name{Local: "p"}, Attr: tc.attrs}, &dom.Node{})
		if tc.none {
			if len(n.Attr) != 0 {
				t.Errorf("%s: attributes %v", name, n.Attr)
			}
			continue
		}
		if len(n.Attr) != 1 || n.Attr[0] != (dom.Attribute{Key: "lang", Val: tc.want}) {
			t.Errorf("%s: attributes %v, want lang %q alone", name, n.Attr, tc.want)
		}
	}
}
