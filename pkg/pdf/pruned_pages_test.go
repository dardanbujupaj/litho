package pdf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestReader_UnreadablePagesListsTheKidsLeftOut pins the report of a page
// tree whose walk leaves kids out: a kid that is no dictionary, one naming an
// object the file lacks and one that is its own ancestor are listed in the
// order the tree lists them, each with a stable reason, while the one page that
// reads is the document's page.
func TestReader_UnreadablePagesListsTheKidsLeftOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 9999 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"(not a page)",
		"<< /Type /Pages /Parent 2 0 R /Kids [5 0 R] /Count 1 >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if n, err := r.PageCount(ctx); err != nil || n != 1 {
		t.Fatalf("PageCount = %d, %v; want 1", n, err)
	}
	got, err := r.UnreadablePages(ctx)
	if err != nil {
		t.Fatalf("UnreadablePages: %v", err)
	}
	want := []models.UnreadablePage{
		{ObjectNum: 4, Reason: "page tree kid is not a dictionary"},
		{ObjectNum: 9999, Reason: "object not found in xref"},
		{ObjectNum: 5, Reason: "page tree kid is its own ancestor"},
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("UnreadablePages:\n got  %s\n want %s", gotJSON, wantJSON)
	}
}

// TestReader_UnreadablePagesEmptyForASoundTree pins that a page tree that
// reads whole reports nothing left out, as an empty list.
func TestReader_UnreadablePagesEmptyForASoundTree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	})
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	got, err := r.UnreadablePages(ctx)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("UnreadablePages = %#v, %v; want an empty list", got, err)
	}
}

// TestPageTreeTooDeep checks that a document whose page tree nests past the
// depth litho walks fails every read and write that would miss a page of it,
// and that one level fewer reads whole.
func TestPageTreeTooDeep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// open returns a document of two pages: one under the root, one under a
	// chain of nodes of pages.
	open := func(t *testing.T, nodes int) *Reader {
		t.Helper()
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		}
		for i := range nodes {
			objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", 5+i))
		}
		objs = append(objs, "<< /Type /Page /MediaBox [0 0 100 100] >>")
		data := buildPDF(objs)
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() }) //nolint:errcheck // A reader over bytes in memory has nothing to lose.
		return r
	}
	const most = 255
	if n, err := open(t, most).PageCount(ctx); err != nil || n != 2 {
		t.Errorf("PageCount = %d, %v; want 2", n, err)
	}
	for name, op := range map[string]func(r *Reader) error{
		"count": func(r *Reader) error {
			_, err := r.PageCount(ctx)
			return err
		},
		"unreadable pages": func(r *Reader) error {
			_, err := r.UnreadablePages(ctx)
			return err
		},
		"merge": func(r *Reader) error { return Merge(ctx, []*Reader{r, r}, io.Discard) },
		"rewrite": func(r *Reader) error {
			w := NewWriter(r)
			defer w.Close()
			return w.WriteTo(ctx, io.Discard, WithFullRewrite())
		},
		"remediation": func(r *Reader) error {
			w := NewWriter(r)
			defer w.Close()
			_, err := w.RemediatePDFA(ctx, models.PDFA2b)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := op(open(t, most+1))
			if !IsInvalidInput(err) || !strings.Contains(err.Error(), "page tree nested deeper than 256 levels") {
				t.Errorf("error %v, want the depth of the page tree", err)
			}
		})
	}
}
