package pdf

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// deepAttachChain nests the /EmbeddedFiles tree far deeper than any producer.
const deepAttachChain = 2000

// attachDepthPDF builds a one-page document whose /Names/EmbeddedFiles tree has
// a shallow leaf at depth 1 and a second branch `chain` nodes deep.
//
// A name-tree node carries /Kids or /Names, never both (the walk returns after
// /Kids), so the two attachments hang off separate branches of the root. The
// root is examined at depth 0 and its kids at depth 1, putting the deep leaf at
// depth `chain`.
func attachDepthPDF(chain int) []byte {
	const pageContent = "0 0 1 RG 10 10 m 20 20 l S\n"
	const shallowData = "SHALLOWATTACHDATA"
	const deepData = "DEEPATTACHDATA"

	chainFirst := 9
	deepFilespec := chainFirst + chain
	deepStream := deepFilespec + 1

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Names << /EmbeddedFiles 5 0 R >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(pageContent), pageContent),
		fmt.Sprintf("<< /Kids [6 0 R %d 0 R] >>", chainFirst),
		"<< /Names [(shallow.txt) 7 0 R] >>",
		"<< /Type /Filespec /F (shallow.txt) /EF << /F 8 0 R >> >>",
		fmt.Sprintf("<< /Type /EmbeddedFile /Length %d >>\nstream\n%s\nendstream",
			len(shallowData), shallowData),
	}
	for i := range chain {
		objNum := chainFirst + i
		if i == chain-1 {
			objs = append(objs, fmt.Sprintf("<< /Names [(deep.txt) %d 0 R] >>", deepFilespec))
			continue
		}
		objs = append(objs, fmt.Sprintf("<< /Kids [%d 0 R] >>", objNum+1))
	}
	objs = append(objs,
		fmt.Sprintf("<< /Type /Filespec /F (deep.txt) /EF << /F %d 0 R >> >>", deepStream),
		fmt.Sprintf("<< /Type /EmbeddedFile /Length %d >>\nstream\n%s\nendstream",
			len(deepData), deepData),
	)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objs)+1, xref)
	return buf.Bytes()
}

// attachNamesIn lists the attachment names the output document carries. It asks
// the reader rather than scanning bytes: attachment edits use an incremental
// update, which keeps every superseded object in the file, so a byte scan
// cannot see a removal however well it worked.
func attachNamesIn(t *testing.T, out *bytes.Buffer) string {
	t.Helper()

	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("Open output: %v", err)
	}
	defer r.Close()
	files, err := r.EmbeddedFiles(ctx)
	if err != nil {
		t.Fatalf("EmbeddedFiles: %v", err)
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// writeWith opens the fixture, applies mutate, and writes.
func writeWith(t *testing.T, chain int, mutate func(*Writer)) (*bytes.Buffer, error) {
	t.Helper()

	ctx := context.Background()
	data := attachDepthPDF(chain)
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	w := NewWriter(r)
	mutate(w)
	var out bytes.Buffer
	return &out, w.WriteTo(ctx, &out)
}

// TestAttachmentEdits_DeepTree pins that adding and removing an attachment read
// the /EmbeddedFiles tree to the bottom. Each rebuilds the tree from what the
// walk collected, so an entry it does not reach is destroyed by an edit of
// another, and removing it reports success having removed nothing.
func TestAttachmentEdits_DeepTree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*Writer)
		want   string
	}{
		{"add", func(w *Writer) { w.AddAttachment("new.txt", []byte("NEWDATA"), "text/plain") }, "deep.txt,new.txt,shallow.txt"},
		{"remove the shallow one", func(w *Writer) { w.RemoveAttachment("shallow.txt") }, "deep.txt"},
		{"remove the deep one", func(w *Writer) { w.RemoveAttachment("deep.txt") }, "shallow.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := writeWith(t, deepAttachChain, tt.mutate)
			if err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			if got := attachNamesIn(t, out); got != tt.want {
				t.Errorf("attachments = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestSplitMerge_DeepAttachmentTree pins that a split and a merge carry every
// attachment of a source however deep its tree nests. Each rebuilds the
// output's tree from the walk of its sources'. Losing one here once cost
// Factur-X documents the invoice that makes them such.
func TestSplitMerge_DeepAttachmentTree(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	open := func() *Reader {
		data := attachDepthPDF(deepAttachChain)
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}

	var split bytes.Buffer
	if err := Split(ctx, open(), []int{1}, &split); err != nil {
		t.Fatalf("Split: %v", err)
	}
	if got, want := attachNamesIn(t, &split), "deep.txt,shallow.txt"; got != want {
		t.Errorf("attachments of the split = %s, want %s", got, want)
	}

	var merged bytes.Buffer
	if err := Merge(ctx, []*Reader{open(), open()}, &merged); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got, want := attachNamesIn(t, &merged), "deep.txt,deep.txt,shallow.txt,shallow.txt"; got != want {
		t.Errorf("attachments of the merge = %s, want %s", got, want)
	}
}
