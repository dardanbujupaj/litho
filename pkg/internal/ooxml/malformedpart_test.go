package ooxml

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestRelationshipByID_MalformedParsedOnce looks up relationships in a part
// that does not parse, as a sheet does once a hyperlink.
func TestRelationshipByID_MalformedParsedOnce(t *testing.T) {
	t.Parallel()
	files := minimalPackage()
	files["word/_rels/document.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		strings.Repeat(`<Relationship Id="a" Type="b" Target="c"/>`, 500) + `<broken>`
	p, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	const source = "word/document.xml"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Relationships(ctx, source); err == nil {
		t.Fatal("the part parses")
	}
	if _, err := p.Relationships(t.Context(), source); !errors.Is(err, office.ErrMalformed) || errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want office.ErrMalformed", err)
	}
	read := *p.elements
	for range 3 {
		if _, ok := p.RelationshipByID(t.Context(), source, "a"); ok {
			t.Error("found a relationship in a part that does not parse")
		}
	}
	if *p.elements != read {
		t.Errorf("%d elements parsed again", *p.elements-read)
	}
}
