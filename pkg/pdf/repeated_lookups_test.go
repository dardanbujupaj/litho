package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/mutations"
)

// manyPagesPDF returns a document of n pages, each with a link to the next one
// and a text field, f1 to fn, which the form lists when listed is set.
func manyPagesPDF(n int, listed bool) []byte {
	const first = 4
	page := func(i int) int { return first + 3*(i%n) }
	var kids, fields strings.Builder
	for i := range n {
		fmt.Fprintf(&kids, "%d 0 R ", page(i))
		if listed {
			fmt.Fprintf(&fields, "%d 0 R ", page(i)+2)
		}
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + fields.String() + "] /DA (/Helv 9 Tf 0 g) >> >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), n),
		"<< /Length 4 >>\nstream\nq Q \nendstream",
	}
	for i := range n {
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 3 0 R /Annots [%d 0 R %d 0 R] >>", page(i)+1, page(i)+2),
			fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /Dest [%d 0 R /Fit] >>", page(i+1)),
			fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Tx /T (f%d) /Rect [10 10 90 30] /F 4 >>", i+1))
	}
	return buildPDF(objs)
}

// TestRepeatedCallsReadTheDocumentOnce pins that a caller that goes through a
// document one field or one page at a time pays for each what it pays in a
// short document: the bytes allocated grow with the number of calls, not with
// its square.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestRepeatedCallsReadTheDocumentOnce(t *testing.T) {
	ctx := context.Background()
	queued := func(queue func(w *Writer, i int) error) func(r *Reader, n int) error {
		return func(r *Reader, n int) error {
			w := NewWriter(r)
			defer w.Close()
			for i := 1; i <= n; i++ {
				if err := queue(w, i); err != nil {
					return err
				}
			}
			return w.WriteTo(ctx, io.Discard)
		}
	}
	setField := queued(func(w *Writer, i int) error {
		w.SetFormField(fmt.Sprintf("f%d", i), "x")
		return nil
	})
	for _, tc := range []struct {
		name   string
		listed bool
		call   func(r *Reader, n int) error
	}{
		{"fields of the form", true, setField},
		{"fields of the pages alone", false, setField},
		{"stamps", true, queued(func(w *Writer, i int) error {
			return w.StampText(TextStamp{Text: "x", X: 10, Y: 10}, i)
		})},
		{"splits", true, func(r *Reader, n int) error {
			for i := 1; i <= n; i++ {
				if err := Split(ctx, r, []int{i}, io.Discard); err != nil {
					return err
				}
			}
			return nil
		}},
		{"annotations", true, func(r *Reader, n int) error {
			for i := 1; i <= n; i++ {
				if _, err := r.ExtractAnnotations(ctx, i); err != nil {
					return err
				}
			}
			return nil
		}},
	} {
		allocated := func(n int) uint64 {
			data := manyPagesPDF(n, tc.listed)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			r := openBytes(t, data)
			defer r.Close()
			if err := tc.call(r, n); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			runtime.ReadMemStats(&after)
			return after.TotalAlloc - before.TotalAlloc
		}
		allocated(10)
		few, many := allocated(150), allocated(1200)
		if many > 12*few {
			t.Errorf("%s: %d bytes for 150 calls, %d for 1200, %.1f times as many for 8 times the calls", tc.name, few, many, float64(many)/float64(few))
		}
	}
}

// fieldTreePDF returns a form of nested and repeated names, of names holding
// periods, of a field without a name, and of fields only the page lists.
func fieldTreePDF() []byte {
	widget := func(entries string) string {
		return "<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /F 4 " + entries + " >>"
	}
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R 8 0 R 9 0 R 10 0 R 99 0 R] /DA (/Helv 9 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Annots [5 0 R 6 0 R 7 0 R 9 0 R 11 0 R 12 0 R 14 0 R] >>",
		"<< /T (a) /FT /Tx /Kids [6 0 R 7 0 R] >>",
		widget("/T (a.b) /FT /Tx"),
		widget("/T (b) /Parent 4 0 R"),
		widget("/T (c) /Parent 4 0 R"),
		"<< /FT /Tx /Kids [11 0 R] >>",
		widget("/T (c) /FT /Tx"),
		widget("/T (c) /FT /Tx"),
		widget("/T (d) /Parent 8 0 R"),
		widget("/T (loose) /Parent 13 0 R"),
		"<< /T (page) /FT /Tx /Kids [12 0 R] >>",
		widget("/T (loose) /FT /Tx"),
	})
}

// TestWriter_FieldsOfARunAreFoundAsOneByOne pins that what one edit reads of
// the form answers the next as the form would: a field set twice keeps the
// last value, one registered by the call before is not registered again, and
// each name reaches the fields it reaches in a write of its own.
func TestWriter_FieldsOfARunAreFoundAsOneByOne(t *testing.T) {
	t.Parallel()
	noop := func(context.Context, *writer.ObjAllocator, *document.Document) error { return nil }
	names := []string{"a.b", "loose", "c", "page.loose", "a.c", "d", "a.b", "loose", "page.loose", "c"}
	write := func(oneByOne bool) []byte {
		return writeQueued(t, fieldTreePDF(), func(w *Writer) {
			for i, name := range names {
				w.SetFormField(name, fmt.Sprintf("v%d", i))
				if oneByOne {
					w.queue("test", mutation{apply: noop})
				}
			}
		})
	}
	together := write(false)
	if oneByOne := write(true); !bytes.Equal(together, oneByOne) {
		t.Errorf("the outputs differ: %d and %d bytes", len(together), len(oneByOne))
	}
	r := openBytes(t, together)
	defer r.Close()
	fields, err := r.FormFields(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, f := range fields {
		got[f.Name] = f.Value
	}
	want := map[string]string{"a.b": "v6", "loose": "v7", "page.loose": "v8", "a.c": "v4", "d": "v5", "c": "v9"}
	if len(got) != len(want) {
		t.Errorf("the form lists %v, want %v", got, want)
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("field %q holds %q, want %q", name, got[name], value)
		}
	}
}

// TestWriter_FieldsFollowTheEditsBetween pins that a field an insertion brings
// is found by the next call, and one a flatten removed no longer is.
func TestWriter_FieldsFollowTheEditsBetween(t *testing.T) {
	t.Parallel()
	src := openBytes(t, manyPagesPDF(1, true))
	defer src.Close()
	out := writeQueued(t, fieldTreePDF(), func(w *Writer) {
		w.SetFormField("a.b", "x")
		if err := w.InsertPages(1, src); err != nil {
			t.Fatal(err)
		}
		w.SetFormField("f1", "inserted")
	})
	if !bytes.Contains(out, []byte("(inserted)")) {
		t.Error("the inserted field does not hold the value set after the insertion")
	}

	target := openBytes(t, fieldTreePDF())
	defer target.Close()
	w := NewWriter(target)
	defer w.Close()
	w.SetFormField("loose", "x")
	w.FlattenForm()
	w.SetFormField("loose", "y")
	if err := w.WriteTo(t.Context(), io.Discard); !errors.Is(err, mutations.ErrFormFieldNotFound) {
		t.Errorf("setting a flattened field returned %v, want %v", err, mutations.ErrFormFieldNotFound)
	}
}
