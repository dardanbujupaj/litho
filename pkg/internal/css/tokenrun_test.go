package css

import (
	"strings"
	"testing"
)

// TestTokenizer_StringsAndURLs checks the values of strings and URLs, with an
// escape and without, and what makes one bad (CSS Syntax 3, 4.3.5 and 4.3.6).
func TestTokenizer_StringsAndURLs(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]token{
		`"a b"c`:       {typ: tString, value: "a b"},
		`'a"\62 é'`:    {typ: tString, value: `a"bé`},
		"\"a\\\nb\"":   {typ: tString, value: "ab"},
		`"é`:           {typ: tString, value: "é", eof: true},
		`"a\`:          {typ: tString, value: "a", eof: true},
		"\"a\nb\"":     {typ: tBadString},
		`url( é/a.b )`: {typ: tURL, value: "é/a.b"},
		`url(a\)b)`:    {typ: tURL, value: "a)b"},
		`url()`:        {typ: tURL},
		`url(a`:        {typ: tURL, value: "a", eof: true},
		`url(a b)`:     {typ: tBadURL},
		`url(a'b)`:     {typ: tBadURL},
		"url(a\x01b)":  {typ: tBadURL},
	} {
		if got := newTokenizer(src, nil).next(); got.typ != want.typ || got.value != want.value || got.eof != want.eof {
			t.Errorf("%q: %+v, want %+v", src, got, want)
		}
	}
}

// TestTokenizer_LongTextTakesNoMemory checks that a string or a URL without an
// escape is a slice of the text: an embedded font is megabytes of it. It is not
// parallel: it counts what the process allocates.
func TestTokenizer_LongTextTakesNoMemory(t *testing.T) { //nolint:paralleltest // see above
	long := strings.Repeat("A", 1<<16)
	for _, src := range []string{`"` + long + `"`, "url(" + long + ")"} {
		if n := testing.AllocsPerRun(10, func() { newTokenizer(src, nil).next() }); n > 4 {
			t.Errorf("%.8s...: %v allocations for a value the text holds", src, n)
		}
	}
}
