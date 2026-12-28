package ooxml

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

func TestBuiltPackage(t *testing.T) {
	ctx := context.Background()
	p := NewPackage(nil)
	p.Relate("", Relationship{ID: "rId1", Type: RelOfficeDocument, Target: "word/document.xml"})
	p.Relate("word/document.xml", Relationship{ID: "rId2", Type: RelImage, Target: "word/media/a.png"})
	root := &Element{Space: NSW, Local: "document"}
	if err := p.AddTree("word/document.xml", root, office.TreeHold{}); err != nil {
		t.Fatal(err)
	}
	p.AddPart("word/media/a.png", func() io.Reader { return strings.NewReader("data") })

	name, err := p.MainPart(ctx)
	if err != nil || name != "word/document.xml" || !p.Has(name) {
		t.Fatalf("main part %q, %v", name, err)
	}
	got, err := p.ParseXML(ctx, name, nil)
	if err != nil || got != root {
		t.Errorf("the tree read is %v, %v", got, err)
	}
	if _, err := p.ParseXML(ctx, name, nil); err == nil {
		t.Error("the tree was handed over twice")
	}
	rel, ok := p.RelationshipByID(ctx, name, "rId2")
	if !ok || rel.Target != "word/media/a.png" {
		t.Errorf("relationship %v, %v", rel, ok)
	}
	for range 2 {
		if b, err := p.Read(ctx, rel.Target); err != nil || string(b) != "data" {
			t.Errorf("part %q, %v", b, err)
		}
	}
	if _, err := p.Read(ctx, "word/none"); !errors.Is(err, ErrNoPart) {
		t.Errorf("a part that was not added: %v", err)
	}
}

func TestAddTree_Depth(t *testing.T) {
	root := &Element{}
	for e, i := root, 0; i < limits.DefaultMaxConvertDepth+1; i++ {
		kid := &Element{}
		e.Children = []*Element{kid}
		e = kid
	}
	if err := NewPackage(nil).AddTree("a", root, office.TreeHold{}); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("a tree deeper than a parse allows: %v", err)
	}
}
