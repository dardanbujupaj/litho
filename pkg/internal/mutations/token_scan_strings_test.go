package mutations

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestScanOutputForTokens_ReadsTheStringsOfADamagedStream pins that the scan
// finds a removed word, in either spelling of a string (ISO 32000-1, 7.3.4), in
// a content stream whose damage ends a content parse: a viewer draws it all the
// same.
func TestScanOutputForTokens_ReadsTheStringsOfADamagedStream(t *testing.T) {
	t.Parallel()
	damages := map[string]struct{ before, after string }{
		"nothing":                      {"", ""},
		"a string left open after":     {"", " (open"},
		"a string left open before":    {"(open Tj ", ""},
		"a hex string left open":       {"", " <6F70"},
		"a hex string cut by a letter": {"<6Fzz ", ""},
		"a stray bracket before":       {"] ", ""},
		"an array left open before":    {"[(open) Tj ", ""},
		"an operator in an array":      {"[(a) Tj (b)] TJ ", ""},
		"a dictionary left open":       {"/P << /MCID 0 BDC ", ""},
		"an image with no end":         {"", " BI /W 6 /H"},
		"a stray parenthesis":          {") ", ""},
	}
	spellings := map[string]string{
		"hexadecimal": "<534543524554> Tj",
		"escaped":     `(SEC\122ET) Tj`,
		"kerned":      "[(SEC) -20 <524554>] TJ",
	}
	for name, d := range damages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for spelling, op := range spellings {
				if spelling == "kerned" && strings.HasPrefix(d.before, "<") {
					continue // Every reader takes the array for a part of the string.
				}
				objs := copiesObjects("")
				objs[4] = streamObject("", []byte("BT /F1 12 Tf "+d.before+op+d.after+" ET"))
				res := scanFor(t, copiesDoc(t, objs, nil, ""), "SECRET")
				if len(res.Hits) != 1 || res.Hits[0].ObjectNum != 4 || len(res.Unreadable) != 0 {
					t.Errorf("%s: %+v, want the copy in object 4", spelling, res)
				}
			}
			objs := copiesObjects("")
			objs[4] = streamObject("", []byte("BT /F1 12 Tf "+d.before+"(KEEP) Tj"+d.after+" ET"))
			if res := scanFor(t, copiesDoc(t, objs, nil, ""), "SECRET"); !res.Clean() {
				t.Errorf("%+v for a damaged stream without a copy, want it clean", res)
			}
		})
	}
}

// TestWrittenStrings pins what is read as a string and what is not.
func TestWrittenStrings(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`(a(b)\)) Tj <61 62> Tj`:   "(a(b)\\))Tj\n<61 62>Tj\n",
		"[(a) -20 (b)] TJ (c) '":   "[(a)(b)]TJ\n(c)Tj\n",
		"/P <</T <61>/N 1>> BDC":   "<61>Tj\n",
		"% (a)\n(b) Tj":            "(b)Tj\n",
		"[(a) [(b) TJ":             "[(a)]TJ\n[(b)]TJ\n",
		"[<61z62> (c)] TJ":         "[<6162>(c)]TJ\n<61>Tj\n",
		`(a <61> (b) \`:            "(a <61> )Tj\n<61>Tj\n(b)Tj\n",
		"<61 (b) <63>":             "<61b63>Tj\n<61 >Tj\n(b)Tj\n<63>Tj\n",
		"1 0 0 1 0 0 cm /Im1 Do ]": "",
	} {
		if got := string(writtenStrings([][]byte{[]byte(in)})); got != want {
			t.Errorf("writtenStrings(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestWrittenStrings_Linear pins that strings left open one after another do not
// each read the rest of the stream.
func TestWrittenStrings_Linear(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{"(", "<", "<z", "[", "(<z", "(\\", "%", "<<"} {
		start := time.Now()
		out := writtenStrings([][]byte{bytes.Repeat([]byte(unit), 1_000_000)})
		if took := time.Since(start); took > testlimit.Duration(2*time.Second) {
			t.Errorf("%q a million times took %v", unit, took)
		}
		if len(out) > 20_000_000 {
			t.Errorf("%q a million times gave %d bytes", unit, len(out))
		}
	}
}
