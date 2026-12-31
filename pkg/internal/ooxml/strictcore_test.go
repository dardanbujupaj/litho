package ooxml

import (
	"strings"
	"testing"
)

// TestCoreProperties_StrictRelationship reads the title of a document that
// relates its core properties under the Strict relationship type.
func TestCoreProperties_StrictRelationship(t *testing.T) {
	t.Parallel()
	files := minimalPackage()
	files["_rels/.rels"] = strings.Replace(packageRels, RelCoreProperties, strictRelPrefix+"metadata/core-properties", 1)
	p, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if name := p.RelatedPart(t.Context(), "", RelCoreProperties); name != "docProps/core.xml" {
		t.Errorf("the core properties are %q, want docProps/core.xml", name)
	}
}
