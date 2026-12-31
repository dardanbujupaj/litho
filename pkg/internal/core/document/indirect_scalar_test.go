package document

import (
	"bytes"
	"testing"
)

// TestReadsIndirectScalars asserts that a page's /UserUnit and the /BaseState of
// the optional content configuration read through a reference: ISO 32000-1,
// 7.3.10 lets any value be one, and passed over, a page came out at another size
// and the layers a document hides came out shown.
func TestReadsIndirectScalars(t *testing.T) {
	t.Parallel()

	data := limitsDocBytes(
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [6 0 R] /D << /BaseState 4 0 R >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] /UserUnit 5 0 R >>",
		"/OFF",
		"2.5",
		"<< /Type /OCG /Name (Layer) >>",
	)
	doc, err := NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.OCConfig.BaseState; got != "OFF" {
		t.Errorf("BaseState = %q, want OFF", got)
	}
	catalog, err := ResolveCatalog(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ResolvePages(t.Context(), doc, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if got := pages[0].UserUnit; got != 2.5 {
		t.Errorf("UserUnit = %v, want 2.5", got)
	}
}
