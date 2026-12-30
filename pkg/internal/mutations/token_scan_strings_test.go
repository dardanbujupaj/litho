package mutations

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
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

// TestWrittenStrings pins what is read as a string, and in which array.
func TestWrittenStrings(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`(a(b)\)) Tj <61 62> Tj`:   "a(b)):0 ab:0",
		"[(a) -20 (b)] TJ (c) '":   "a:1 b:1 c:0",
		"/P <</T <61>/N 1>> BDC":   "a:0",
		"% (a)\n(b) Tj":            "b:0",
		"[(a) [(b) TJ":             "a:1 b:2",
		"[<61z62> (c)] TJ":         "a:0 ab:1 c:1",
		`(a <61> (b) \`:            "a <61> :0 a:0 b:0",
		"<61 (b) <63>":             "a:0 a\xb60:0 b:0 c:0",
		"() Tj <> Tj (a) Tj ((":    "a:0",
		"1 0 0 1 0 0 cm /Im1 Do ]": "",
	} {
		var got []string
		err := writtenStrings(context.Background(), [][]byte{[]byte(in)}, func(s ast.PdfString, array int) {
			got = append(got, fmt.Sprintf("%s:%d", string(s), array))
		})
		slices.Sort(got)
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("writtenStrings(%q) = %q, %v, want %q", in, strings.Join(got, " "), err, want)
		}
	}
}

// TestScanOutputForTokens_ReadsAnArrayPastAPiece pins that a word split across an
// array is found where the strings between two pieces divide it.
func TestScanOutputForTokens_ReadsAnArrayPastAPiece(t *testing.T) {
	t.Parallel()
	for _, before := range []int{maxStringPiece - 4, maxStringPiece - 2, 3 * maxStringPiece} {
		objs := copiesObjects("")
		objs[4] = streamObject("", []byte("BT ["+strings.Repeat("(a)", before/3)+"(SEC) -20 <52> (ET)] TJ ET"))
		if res := scanFor(t, copiesDoc(t, objs, nil, ""), "SECRET"); len(res.Hits) != 1 || len(res.Unreadable) != 0 {
			t.Errorf("after %d bytes: %+v, want the copy", before, res)
		}
	}
}

// TestWrittenStrings_Linear pins that strings left open one after another do not
// each read the rest of the stream, and that the strings held at once do not
// grow with it: each takes many times the bytes that write it.
func TestWrittenStrings_Linear(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{"(", "(a", "<", "<z", "<4z", "[", "[(a", "(<z", "(\\", "%", "<<"} {
		start := time.Now()
		w := stringWriter{ctx: context.Background(), visit: func(ast.PdfString, int) {}}
		data := bytes.Repeat([]byte(unit), 1_000_000)
		w.read(data)
		if w.err != nil {
			t.Errorf("%q a million times: %v", unit, w.err)
		}
		if took := time.Since(start); took > testlimit.Duration(2*time.Second) {
			t.Errorf("%q a million times took %v", unit, took)
		}
		if held := cap(w.out) + 8*cap(w.arrays); held > 1<<20+2*len(data) {
			t.Errorf("%q a million times held %d bytes", unit, held)
		}
	}
}
