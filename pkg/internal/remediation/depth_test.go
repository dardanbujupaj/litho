package remediation

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestInjectDefaultColorSpace_DepthCostsBoundedStack pins that forms and Type 3
// fonts nested as deep as the file says each take the default space, on a
// stack of a few megabytes.
func TestInjectDefaultColorSpace_DepthCostsBoundedStack(t *testing.T) {
	const depth = 40_000
	form := func(resources string) string {
		return walkOrderStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << "+resources+" >>", "0 0 10 10 re f")
	}
	for _, tc := range []struct {
		name string
		link func(next int) string
	}{
		{"forms", func(next int) string { return form(fmt.Sprintf("/XObject << /X %d 0 R >>", next)) }},
		{"Type 3 fonts", func(next int) string {
			return walkOrderType3(fmt.Sprintf("/Resources << /Font << /F %d 0 R >> >>", next))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objs := []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /X 4 0 R >> >> >>",
				form("/XObject << /X 5 0 R >> /Font << /F 5 0 R >>"),
			}
			for range depth {
				objs = append(objs, tc.link(len(objs)+2))
			}
			objs = append(objs, "null")
			doc, alloc := newTestDoc(t, walkOrderPDF(objs))
			ctx := context.Background()
			catalog, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: 1})
			if err != nil {
				t.Fatal(err)
			}
			space := func() ast.PdfArray { return ast.PdfArray{ast.PdfName("ICCBased")} }
			testlimit.Stack(t, 24<<20, func() {
				if _, err := injectDefaultColorSpace(ctx, alloc, doc, catalog, "DefaultRGB", space, nil); err != nil {
					t.Fatal(err)
				}
			})
			for num := 3; num < len(objs); num++ {
				var dict ast.PdfDict
				switch v := alloc.Pending()[num].(type) {
				case ast.PdfDict:
					dict = v
				case ast.PdfStream:
					dict = v.Dict
				}
				if !strings.Contains(fmt.Sprint(dict["Resources"]), "DefaultRGB") {
					t.Fatalf("object %d of %d has no default space: %v", num, len(objs), dict["Resources"])
				}
			}
		})
	}
}

// TestFixXObjects_MaskDepthCostsNoStack pins that the images masks name in turn,
// as many as the file says, are each repaired, on no stack to speak of.
func TestFixXObjects_MaskDepthCostsNoStack(t *testing.T) {
	const depth = 60_000
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}
	for i := range depth {
		key := []string{"SMask", "Mask"}[i%2]
		objs = append(objs, walkOrderStream(fmt.Sprintf("/Subtype /Image /Interpolate true /%s %d 0 R", key, len(objs)+2), "a"))
	}
	objs = append(objs, walkOrderStream("/Subtype /Image /Interpolate true /SMask 3 0 R", "a"))
	doc, alloc := newTestDoc(t, walkOrderPDF(objs))
	resources := ast.PdfDict{"XObject": ast.PdfDict{"I": ast.PdfIndirectRef{ObjectNum: 3}}}
	var notes []string
	testlimit.Stack(t, 8<<20, func() {
		var err error
		if notes, err = fixXObjects(context.Background(), alloc, doc, resources, map[int]bool{}, 0); err != nil {
			t.Fatal(err)
		}
	})
	if len(notes) != depth+1 {
		t.Fatalf("%d notes, want %d", len(notes), depth+1)
	}
	// A mask is written, and reported, before the image that names it.
	if want := "set /Interpolate to false in image I"; notes[depth] != want {
		t.Errorf("last note %q, want %q", notes[depth], want)
	}
	for num := 3; num <= len(objs); num++ {
		if s, _ := alloc.Pending()[num].(ast.PdfStream); s.Dict["Interpolate"] != ast.PdfBool(false) {
			t.Fatalf("image %d of %d keeps its /Interpolate", num, len(objs))
		}
	}
}

// TestHasRenderableValue_Chain pins that a value behind references that follow
// one another is read at their end, on no stack to speak of, and that one that
// refers to itself has none.
func TestHasRenderableValue_Chain(t *testing.T) {
	const depth = 200_000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"3 0 R",
		"5 0 R",
		"4 0 R",
	}
	first := len(objs) + 1
	for range depth {
		objs = append(objs, fmt.Sprintf("%d 0 R", len(objs)+2))
	}
	objs = append(objs, "(value)")
	doc, _ := newTestDoc(t, walkOrderPDF(objs))
	testlimit.Stack(t, 8<<20, func() {
		for num, want := range map[int]bool{first: true, 3: false, 4: false} {
			if got := hasRenderableValue(context.Background(), doc, ast.PdfIndirectRef{ObjectNum: num}); got != want {
				t.Errorf("object %d renders a value = %v, want %v", num, got, want)
			}
		}
	})
}
