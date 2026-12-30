package structure

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/models"
)

// ExtractFormulas walks the structure tree and extracts MathML from /Formula
// elements that carry an /AF (Associated Files) array with a MathML stream.
func ExtractFormulas(ctx context.Context, doc *document.Document) ([]models.FormulaElement, error) {
	// document.ResolveCatalog honours the trailer /Root, recovers by scanning
	// when it names a non-catalog (ISO 32000-1, 7.5.5, Table 15 requires it to be
	// the catalog), and still accepts a catalog written directly in the trailer,
	// which a reference-based lookup cannot represent.
	resolved, err := document.ResolveCatalog(ctx, doc)
	if err != nil || resolved == nil || resolved.Dict == nil {
		return nil, nil //nolint:nilerr // No readable catalog holds no structure tree.
	}
	catalog := resolved.Dict

	strObj, ok := catalog["StructTreeRoot"]
	if !ok {
		return nil, nil
	}
	strRes, err := resolve(ctx, doc, strObj)
	if err != nil {
		return nil, nil //nolint:nilerr // An unresolvable /StructTreeRoot is null (ISO 32000-1, 7.3.10): no formula to extract.
	}
	strDict, ok := strRes.(ast.PdfDict)
	if !ok {
		return nil, nil
	}

	kObj, ok := strDict["K"]
	if !ok {
		return nil, nil
	}

	// A page tree litho cannot read leaves every marked-content reference on
	// page 0, unresolved, rather than failing the extraction.
	var pageMap map[ast.PdfIndirectRef]int
	if pages, err := document.ResolvePages(ctx, doc, resolved); err != nil {
		doc.Logger.Debug("formulas: page tree unreadable, marked content left without a page", slog.Any("error", err))
	} else {
		pageMap = document.BuildPageMap(pages)
	}

	return findFormulas(ctx, doc, pageMap, kObj)
}

// maxNestedFormulas caps how many /Formula elements hold one another. Anti-DoS
// guard, not spec-mandated: each reports the marked content of everything below
// it, so the content of the innermost is listed once for each. A real formula
// holds no other.
const maxNestedFormulas = 200

// findFormulas returns the /Formula elements of the structure tree below kObj,
// a /K value, that carry MathML or hold marked content, in reading order. Each
// object is walked once, elements and /K arrays written as objects of their own
// alike: a structure tree is a strict tree (ISO 32000-1, 14.7.2). Formulas
// nested past [maxNestedFormulas] are an error.
func findFormulas(ctx context.Context, doc *document.Document, pageMap map[ast.PdfIndirectRef]int, kObj ast.PdfObject) ([]models.FormulaElement, error) {
	w := formulaWalk{doc: doc, pageMap: pageMap, visited: make(map[int]bool)}
	if err := document.Descend(ctx, ast.PdfArray{kObj}, holder{}, func(obj ast.PdfObject, in holder) (ast.PdfArray, holder, error) {
		return w.visit(ctx, obj, in)
	}); err != nil {
		return nil, err
	}
	var formulas []models.FormulaElement
	for _, f := range w.found {
		if f.MathML != "" || len(f.Content) > 0 {
			formulas = append(formulas, f.FormulaElement)
		}
	}
	return formulas, nil
}

// formulaWalk reads the formulas of a structure tree and gathers the marked
// content each holds.
type formulaWalk struct {
	doc     *document.Document
	pageMap map[ast.PdfIndirectRef]int
	visited map[int]bool
	found   []*openFormula
}

// holder is what an item of the tree sits in: the structure element's /Pg, and
// the innermost formula, nil when none does.
type holder struct {
	pg      ast.PdfObject
	formula *openFormula
}

// openFormula is a formula the walk found, the one that holds it, and how many
// do.
type openFormula struct {
	models.FormulaElement
	outer *openFormula
	depth int
}

// visit reads obj, an item of a /K that in holds, and returns what obj holds in
// turn. Per ISO 32000-1, Table 323 an integer in /K is an MCID on the element's
// /Pg page, and per Table 324 a marked-content reference names its own /Pg or
// else takes the element's. A nested structure element is read against its own
// /Pg alone: the spec gives an element without one no page, so its integer
// MCIDs report page 0 rather than an ancestor's guess. A reference into another
// stream than the page's content (/Stm, Table 324) is left out, since its MCID
// does not number the page's marked content.
func (w *formulaWalk) visit(ctx context.Context, obj ast.PdfObject, in holder) (ast.PdfArray, holder, error) {
	if document.VisitedBefore(obj, w.visited) {
		return nil, in, nil
	}
	resolved, err := resolve(ctx, w.doc, obj)
	if err != nil {
		return nil, in, nil //nolint:nilerr // An unresolvable kid is null (ISO 32000-1, 7.3.10).
	}
	switch v := resolved.(type) {
	case ast.PdfInt:
		w.add(in.formula, in.pg, intconv.Clamp(v))
	case ast.PdfArray:
		return v, in, nil
	case ast.PdfDict:
		role, _ := resolve(ctx, w.doc, v["S"]) // Best-effort: an unreadable /S names no Formula.
		if name, _ := role.(ast.PdfName); name == "Formula" {
			f := &openFormula{outer: in.formula}
			if f.outer != nil {
				f.depth = f.outer.depth + 1
			}
			if f.depth >= maxNestedFormulas {
				return nil, in, fmt.Errorf("%w: /Formula elements nest deeper than %d levels", document.ErrMalformedPDF, maxNestedFormulas)
			}
			f.MathML = extractMathMLFromAF(ctx, w.doc, v)
			w.found = append(w.found, f)
			in.formula = f
		}
		if mcidObj, ok := v["MCID"]; ok {
			if _, inStream := v["Stm"]; inStream {
				return nil, in, nil
			}
			mcidRes, _ := resolve(ctx, w.doc, mcidObj) // Best-effort: an unreadable /MCID names no content.
			if mcid, ok := mcidRes.(ast.PdfInt); ok {
				own := in.pg
				if mcrPg, has := v["Pg"]; has {
					own = mcrPg
				}
				w.add(in.formula, own, intconv.Clamp(mcid))
			}
			return nil, in, nil
		}
		return ast.PdfArray{v["K"]}, holder{pg: v["Pg"], formula: in.formula}, nil
	}
	return nil, in, nil
}

// add records mcid, on the page pg names, in f and each formula that holds it:
// page 0 when pg is absent or names no page of the page tree.
func (w *formulaWalk) add(f *openFormula, pg ast.PdfObject, mcid int) {
	ref, _ := pg.(ast.PdfIndirectRef) // Tables 323 and 324 require /Pg to be indirect; a direct one names no page.
	for ; f != nil; f = f.outer {
		f.Content = append(f.Content, models.MarkedContentRef{Page: w.pageMap[ref], MCID: mcid})
	}
}

// extractMathMLFromAF extracts MathML XML from the /AF array of a structure
// element. It looks for a file spec with /AFRelationship /Supplement and
// MIME type application/mathml+xml.
func extractMathMLFromAF(ctx context.Context, doc *document.Document, dict ast.PdfDict) string {
	afObj, ok := dict["AF"]
	if !ok {
		return ""
	}

	afRes, err := resolve(ctx, doc, afObj)
	if err != nil {
		return ""
	}

	// /AF can be a single file spec or an array.
	var specs []ast.PdfObject
	switch v := afRes.(type) {
	case ast.PdfArray:
		specs = v
	case ast.PdfDict:
		specs = []ast.PdfObject{v}
	default:
		return ""
	}

	for _, specObj := range specs {
		specRes, err := resolve(ctx, doc, specObj)
		if err != nil {
			continue
		}
		specDict, ok := specRes.(ast.PdfDict)
		if !ok {
			continue
		}

		// Check /AFRelationship is /Supplement.
		if relObj, ok := specDict["AFRelationship"]; ok {
			relRes, _ := resolve(ctx, doc, relObj)
			if relName, ok := relRes.(ast.PdfName); ok {
				if relName != "Supplement" {
					continue
				}
			}
		}

		// Get the embedded file from /EF -> /F.
		efObj, ok := specDict["EF"]
		if !ok {
			continue
		}
		efRes, err := resolve(ctx, doc, efObj)
		if err != nil {
			continue
		}
		efDict, ok := efRes.(ast.PdfDict)
		if !ok {
			continue
		}

		fObj, ok := efDict["F"]
		if !ok {
			continue
		}
		fRes, err := resolve(ctx, doc, fObj)
		if err != nil {
			continue
		}

		stream, ok := fRes.(ast.PdfStream)
		if !ok {
			continue
		}

		// Check MIME type if available.
		if subtypeObj, ok := stream.Dict["Subtype"]; ok {
			stRes, _ := resolve(ctx, doc, subtypeObj)
			if stName, ok := stRes.(ast.PdfName); ok {
				// PDF MIME types use # encoding: application#2Fmathml+xml
				// or may be stored as a plain name.
				s := string(stName)
				if s != "application/mathml+xml" && s != "application#2Fmathml+xml" {
					continue
				}
			}
		}

		data, err := doc.DecodeStream(ctx, stream)
		if err != nil {
			continue
		}

		xml := string(data)
		if xml != "" {
			return xml
		}
	}

	return ""
}
