package css

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// matchedIDs returns the ids of the elements of doc that match the selector
// src, in tree order, and the steps the matching took.
func matchedIDs(t *testing.T, doc *html.Node, src string) (ids []string, steps int) {
	t.Helper()
	toks, _ := parseComponentValues(src, nil)
	sels, err := parseSelectorList(toks, false)
	if err != nil {
		t.Fatalf("%s does not parse", src)
	}
	m := newMatcher("", 0, false, nil)
	for e := range doc.Descendants() {
		if e.Type == html.ElementNode && m.matches(sels[0], e) {
			id, _ := attr(e, "id")
			ids = append(ids, id)
		}
	}
	return ids, m.steps
}

// TestFormControlsOfOneForm checks the states a control shares with the others
// of its form, or of its document when it has none (HTML Standard, 4.10.5.1.18
// and 4.16.3).
func TestFormControlsOfOneForm(t *testing.T) {
	t.Parallel()
	doc := parseHTML(t, `<body>
<input id=a1 type=radio name=x><input id=a2 type=radio name=x checked><input id=b1 type=radio name=y>
<form><input id=c1 type=radio name=x><input id=d1 type=radio name=y checked><input id=d2 type=radio name=y><input id=e1 type=radio>
<button id=s1 type=button></button><button id=s2></button><button id=s3></button></form>
<form><input id=f1 type=radio name=y required><button id=s4></button></form>
<fieldset disabled><p><input id=g1></p><legend><input id=g2></legend><legend><input id=g3></legend><input id=g4></fieldset>
<fieldset disabled><input id=h1></fieldset>`)
	for src, want := range map[string]string{
		"input:indeterminate": "b1 c1 e1 f1",
		"input:invalid":       "f1",
		"button:default":      "s2 s4",
		"input:disabled":      "g1 g3 g4 h1",
	} {
		if got, _ := matchedIDs(t, doc, src); !slices.Equal(got, strings.Fields(want)) {
			t.Errorf("%s matches %v, want %s", src, got, want)
		}
	}
}

// TestRadioGroupsAreSearchedOnce bounds the walk for the checked button of the
// radio groups: the tree is walked once, not for each button.
func TestRadioGroupsAreSearchedOnce(t *testing.T) {
	t.Parallel()
	const buttons = 1000
	doc := parseHTML(t, strings.Repeat("<input type=radio name=x>", buttons)+"<input type=radio name=y checked>")
	ids, steps := matchedIDs(t, doc, "input:indeterminate")
	if len(ids) != buttons {
		t.Errorf("%d buttons match, want %d", len(ids), buttons)
	}
	if want := 4 * buttons; steps > want {
		t.Errorf("%d steps, want at most %d", steps, want)
	}
}
