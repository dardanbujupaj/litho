package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// dpartCyclePDF builds a /DPartRoot node whose only kid is itself.
//
// 425 bytes. Before the visited set this killed the process: a recursive walk
// resolves every kid through ResolveDict, whose cycle guard is per-resolution,
// so re-resolving the same reference from a fresh frame succeeds every time and
// the walk recurses forever. Measured with the max stack lowered to 48 MiB:
// "runtime: goroutine stack exceeds 50331648-byte limit / fatal error: stack
// overflow". A stack overflow is a fatal runtime error, not a panic, so the
// recover() every pkg/pdf entry point installs cannot convert it.
func dpartCyclePDF() []byte {
	return buildDestPDF(
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /DPM << /Cyc (yes) >> /K [4 0 R] >>",
	)
}

// dpartChainPDF builds an acyclic /DPartRoot chain `depth` nodes long whose
// last node parents the page, so the DPM reaches it.
func dpartChainPDF(depth int) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}
	for i := range depth {
		if i == depth-1 {
			objs = append(objs, "<< /DPM << /Leaf (yes) >> /K [3 0 R] >>")
		} else {
			objs = append(objs, fmt.Sprintf("<< /K [%d 0 R] >>", 4+i+1))
		}
	}
	return buildDestPDF(objs...)
}

// metadataWithin reads the metadata of the only page on its own goroutine so a hang fails the
// test instead of stalling the package, mirroring the deadline idiom used by
// destination_test.go, xref_test.go and nametree_test.go.
//
// It cannot rescue a stack overflow: that kills the process outright, which is
// exactly why removing the guard shows up as a non-zero `go test` exit rather
// than a failed assertion.
func metadataWithin(t *testing.T, data []byte, d time.Duration) map[string]string {
	t.Helper()

	var metadata map[string]string
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		doc, derr := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
		if derr != nil {
			err = derr
			return
		}
		cat, cerr := ResolveCatalog(context.Background(), doc)
		if cerr != nil {
			err = cerr
			return
		}
		pages, perr := ResolvePages(context.Background(), doc, cat)
		if perr != nil || len(pages) != 1 {
			err = fmt.Errorf("%d pages, want 1: %w", len(pages), perr)
			return
		}
		metadata, err = doc.PartMetadata(context.Background(), pages[0])
	}()

	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("the metadata was not read within %v", d)
	}
	if err != nil {
		t.Fatalf("reading the metadata: %v", err)
	}
	return metadata
}

// TestPartMetadata_SelfReferencingKidTerminates pins that a /DPart node
// naming itself as its own kid is walked once rather than forever.
func TestPartMetadata_SelfReferencingKidTerminates(t *testing.T) {
	t.Parallel()

	metadata := metadataWithin(t, dpartCyclePDF(), 20*time.Second)
	if metadata["Cyc"] != "" {
		t.Errorf("metadata = %v for a page no part lists, want none", metadata)
	}
}

// TestPartMetadata_AcyclicChainStillCarriesDPM is the control. A guard that
// refused to recurse at all would satisfy the test above while silently
// dropping every document part's metadata.
func TestPartMetadata_AcyclicChainStillCarriesDPM(t *testing.T) {
	t.Parallel()

	for _, depth := range []int{1, 2, 500} {
		metadata := metadataWithin(t, dpartChainPDF(depth), 20*time.Second)
		if got := metadata["Leaf"]; got != "yes" {
			t.Errorf("depth %d: DPM[Leaf] = %q, want \"yes\": the walk stopped short", depth, got)
		}
	}
}

// TestPartMetadata_RepeatedKidIsNotAnError covers the shape a visited set
// could plausibly break: the same node legitimately appearing twice under
// different parents. It must still be walked, just not re-walked below itself.
func TestPartMetadata_RepeatedKidIsNotAnError(t *testing.T) {
	t.Parallel()

	// Root names node 5 twice. Node 5 parents the page.
	data := buildDestPDF(
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /K [5 0 R 5 0 R] >>",
		"<< /DPM << /Leaf (yes) >> /K [3 0 R] >>",
	)

	metadata := metadataWithin(t, data, 20*time.Second)
	if got := metadata["Leaf"]; got != "yes" {
		t.Errorf("DPM[Leaf] = %q, want \"yes\": a repeated kid was dropped entirely", got)
	}
}

// TestPartMetadata_SharedNodeResolvesDeterministically pins the one
// behaviour the visited set genuinely changes: a node reachable by two paths is
// walked on the first and skipped on the second, where the unguarded walk took
// the last. ISO 32000-2, 14.12 describes the document part hierarchy as a tree,
// so two parents naming one node is malformed either way. What must hold is that
// the page keeps its metadata: the guard may not cost a page its DPM.
func TestPartMetadata_SharedNodeResolvesDeterministically(t *testing.T) {
	t.Parallel()

	// Nodes 5 and 6 both name node 7, which parents the page.
	data := buildDestPDF(
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /K [5 0 R 6 0 R] >>",
		"<< /DPM << /Branch (first) >> /K [7 0 R] >>",
		"<< /DPM << /Branch (second) >> /K [7 0 R] >>",
		"<< /DPM << /Leaf (yes) >> /K [3 0 R] >>",
	)

	metadata := metadataWithin(t, data, 20*time.Second)
	if got := metadata["Leaf"]; got != "yes" {
		t.Fatalf("DPM[Leaf] = %q, want \"yes\": the shared node was skipped outright", got)
	}
	if got := metadata["Branch"]; got != "first" {
		t.Errorf("DPM[Branch] = %q, want \"first\": the walk is no longer deterministic", got)
	}
}

// TestPartMetadata_DepthCostsNoStack pins that the depth of the hierarchy,
// which the file sets, takes no goroutine stack: a stack that runs out ends the
// process. The stack in use after the walk is what a recursive one would leave
// grown, at more than a kilobyte a level.
func TestPartMetadata_DepthCostsNoStack(t *testing.T) {
	const depth = 50_000
	var before, after runtime.MemStats
	data := dpartChainPDF(depth)
	runtime.GC()
	runtime.ReadMemStats(&before)
	metadata := metadataWithin(t, data, time.Minute)
	runtime.ReadMemStats(&after)
	if metadata["Leaf"] != "yes" {
		t.Errorf("metadata = %v, want the entry of the deepest part", metadata)
	}
	if grown := int64(after.StackInuse) - int64(before.StackInuse); grown > 8<<20 {
		t.Errorf("the walk of %d levels grew the stacks by %d MiB", depth, grown>>20)
	}
}

// TestPartMetadata_InheritedEntriesAreNotCopiedDown pins that a part keeps its
// own entries alone: copied down a chain where each part adds one, they grow
// with the square of its length.
func TestPartMetadata_InheritedEntriesAreNotCopiedDown(t *testing.T) {
	const depth = 4000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}
	for i := range depth {
		next := 5 + i
		if i == depth-1 {
			next = 3
		}
		objs = append(objs, fmt.Sprintf("<< /DPM << /K%d (v) /Near (%d) >> /K [%d 0 R] >>", i, i, next))
	}
	data := buildDestPDF(objs...)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	metadata := metadataWithin(t, data, time.Minute)
	runtime.ReadMemStats(&after)
	if len(metadata) != depth+1 {
		t.Errorf("%d entries, want %d: one for each part, and the one they share", len(metadata), depth+1)
	}
	if want := fmt.Sprint(depth - 1); metadata["Near"] != want {
		t.Errorf("Near = %q, want %q, the nearest part's", metadata["Near"], want)
	}
	if spent := (after.TotalAlloc - before.TotalAlloc) >> 20; spent > 200 {
		t.Errorf("reading %d parts allocated %d MiB", depth, spent)
	}
}

// TestPartMetadata_IsTheCallersOwn pins that a caller that edits the map edits
// nothing a later call returns.
func TestPartMetadata_IsTheCallersOwn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	doc := objsDoc(t,
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /DPM << /A (a) >> /K [3 0 R] >>",
	)
	page := &Page{Ref: ast.PdfIndirectRef{ObjectNum: 3}}
	for range 2 {
		metadata, err := doc.PartMetadata(ctx, page)
		if err != nil {
			t.Fatal(err)
		}
		if metadata["A"] != "a" {
			t.Fatalf("A = %q, want \"a\"", metadata["A"])
		}
		metadata["A"] = "edited"
	}
}

// TestPartMetadata_CancelledWalkIsNotKept pins that a walk its context ended is
// an error, and that the next call reads the metadata whole.
func TestPartMetadata_CancelledWalkIsNotKept(t *testing.T) {
	t.Parallel()
	doc := objsDoc(t,
		"<< /Type /Catalog /Pages 2 0 R /DPartRoot 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /DPM << /A (a) >> /K [3 0 R] >>",
	)
	page := &Page{Ref: ast.PdfIndirectRef{ObjectNum: 3}}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.PartMetadata(ended, page); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
	metadata, err := doc.PartMetadata(context.Background(), page)
	if err != nil || metadata["A"] != "a" {
		t.Errorf("metadata = %v, err %v after a cancelled call, want the part's entry", metadata, err)
	}
}

// TestPartMetadata_PageNamesItsOwnPart pins the answer for a page no part
// lists: the entries of the part its own /DPart names.
func TestPartMetadata_PageNamesItsOwnPart(t *testing.T) {
	t.Parallel()
	metadata := metadataWithin(t, buildDestPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /DPart 4 0 R >>",
		"<< /DPM << /A /name /B 3 >> >>",
	), 20*time.Second)
	if len(metadata) != 1 || metadata["A"] != "name" {
		t.Errorf("metadata = %v, want A alone: B is no string and no name", metadata)
	}
}
