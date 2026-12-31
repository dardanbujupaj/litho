package remediation

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// matchLangClauses matches the /Lang violations proper, across the specs that
// state them.
//
// ISO 14289-1 states its language requirements in clause 7.2 exactly, and the
// clause is matched exactly for that reason: [clausePrefix] is a string prefix
// test, so "7.2" also matches 7.20 and every 7.21.x clause, which is the whole
// PDF/UA-1 FONT family (CMaps, embedding, ToUnicode, .notdef). Claiming those
// here made clause 7.21.8 look repaired while no fixer could touch it. The
// other three clauses have no such neighbour, measured against the rule table.
func matchLangClauses(v compliance.Violation) bool {
	return clausePrefix(v, "6.7.4", "6.8.4", "8.4.4") || v.Rule.Clause == "7.2"
}

// matchCatalogLang matches the /Lang violations this fixer repairs and, under
// PDF/UA-1, the violations answered by the fixers whose repair writes text in
// a natural language.
//
// ISO 14289-1, 7.2 requires the natural language of such text to be
// determined, and text a repair writes declares none, so only the catalog
// /Lang determines it. xmp-metadata writes dc:title as a language alternative
// with an x-default entry, which veraPDF's 7.2 test 33 (xDefault == false ||
// gContainsCatalogLang == true) then judges, and auto-tag and figure-alt write
// the /Alt of a Figure (test 22), form-tooltip a /TU (test 25) and a widget
// /Contents (test 24). None of that text is in the document the violations
// are judged on, so claiming the 7.2 findings alone left the catalog /Lang to
// a second remediation round, run on the first round's output. The claim is
// harmless where the text needs no language after all: the repair only adds a
// /Lang the catalog lacks. PDF/UA-2 needs no such claim, since ISO 14289-2,
// 8.4.4 requires the catalog /Lang outright.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100811 and thread_300_300189, pdfcpu
//     pkg_testdata__empty.pdf, pkg_testdata__blank-scan.pdf and
//     pkg_testdata__HL1396.pdf, and 19 pdfjs files, among them issue4379.pdf
//     and issue8823.pdf: their source reports no 7.2 finding, and each
//     PDF/UA-1 remediation, default and aggressive, took a second round for
//     the catalog /Lang alone, once the dc:title xmp-metadata wrote failed
//     test 33 and, on the auto-tagged scans, each Figure /Alt test 22.
//   - All corpora: over the PDF/UA-1 remediations, default and aggressive,
//     of 343 sampled files, those 24 now take one round and no residual
//     moves. No other file took a second round for catalog-lang. veraPDF
//     1.30 passes 23 of the 24 one-round outputs, as it passed the two-round
//     ones, and cannot read the page tree of poppler-85140-0.pdf in either.
func matchCatalogLang(v compliance.Violation) bool {
	return matchLangClauses(v) || (v.Rule.Specification == "ISO_14289_1" && writesLanguageText(v))
}

// writesLanguageText reports whether v is answered by a fixer whose repair
// writes text in a natural language: the dc:title of xmp-metadata, the Figure
// /Alt of auto-tag and figure-alt, and the /TU and /Contents of form-tooltip.
func writesLanguageText(v compliance.Violation) bool {
	return matchXMP(v) || matchAutoTag(v) || matchFigureAlt(v) || matchFormTooltip(v)
}

// fixCatalogLang repairs the document language. With a language the caller
// stated ([Options.Lang]), it adds a missing catalog /Lang and replaces an
// invalid one. Without one, it writes none: no processor can tell the
// language of a document that states none, so a missing /Lang stays for
// the residual (ISO 14289-1, 7.2; ISO 14289-2, 8.4.4), and an invalid one
// is removed, which leaves a PDF/A file, which requires no language,
// conforming (ISO 19005-1, 6.8.4; ISO 19005-2, 6.8.4). It also strips
// invalid /Lang entries from the StructTreeRoot and from structure
// elements, indirect and inline. An element that loses its /Lang inherits
// its nearest valid ancestor's language, ultimately the catalog /Lang, per
// ISO 32000-1:2008 §14.9.2. Validity is the BCP 47 / RFC 3066 form §14.9.2
// requires, checked via [compliance.IsValidLangTag] (reused, not
// re-derived).
func fixCatalogLang(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, opts Options, _ []compliance.Violation, profile string) ([]string, error) {
	// A document with no catalog reference cannot take a catalog /Lang. Skip,
	// as fixXMP and fixXMPSchema do: an error here discards the repairs of
	// every other fixer, and this fixer also runs for violations that are not
	// its own (see matchCatalogLang).
	catalogRef, ok := catalogRefForFixer(ctx, doc)
	if !ok {
		return nil, nil
	}
	catalogDict := resolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	if catalogDict == nil {
		return nil, fmt.Errorf("resolving catalog")
	}

	lang := opts.Lang
	var fixes []string

	// Catalog /Lang: add when missing, replace when present but invalid,
	// with the caller's language; without one, remove an invalid one.
	if langObj, present := catalogDict["Lang"]; !present {
		if lang != "" {
			newCatalog := make(ast.PdfDict, len(catalogDict)+1)
			maps.Copy(newCatalog, catalogDict)
			newCatalog["Lang"] = ast.PdfString(lang)
			alloc.AllocAt(catalogRef.ObjectNum, newCatalog)
			fixes = append(fixes, fmt.Sprintf("set catalog /Lang to %q", lang))
		}
	} else if !langTagValid(ctx, doc, langObj, requiresDeclaredLang(profile)) || (langUnknown(ctx, doc, langObj) && requiresDeclaredLang(profile)) {
		newCatalog := make(ast.PdfDict, len(catalogDict))
		maps.Copy(newCatalog, catalogDict)
		if lang != "" {
			newCatalog["Lang"] = ast.PdfString(lang)
			fixes = append(fixes, fmt.Sprintf("replaced invalid catalog /Lang with %q", lang))
		} else {
			delete(newCatalog, "Lang")
			fixes = append(fixes, "removed invalid catalog /Lang")
		}
		alloc.AllocAt(catalogRef.ObjectNum, newCatalog)
	}

	// Structure tree: strip an invalid /Lang from the StructTreeRoot and any
	// structure element so it inherits a valid ancestor's language, ultimately
	// the catalog /Lang set above, rather than carrying a malformed tag.
	requireDeclared := requiresDeclaredLang(profile)
	if n := repairStructElemLangs(ctx, alloc, doc, catalogDict, requireDeclared); n > 0 {
		fixes = append(fixes, fmt.Sprintf("removed invalid /Lang from %d structure element(s)", n))
	}

	if len(fixes) == 0 {
		return nil, nil
	}
	return fixes, nil
}

// requiresDeclaredLang reports whether the profile insists the document name a
// natural language rather than declare it unknown.
//
// ISO 32000-1, 14.9.2 lets the empty text string stand for "the language is
// unknown", and [compliance.IsValidLangTag] accepts it on that basis. PDF/UA
// does not: ISO 14289-1, 7.2 and ISO 14289-2, 8.4.4 require the default
// language to be identified, which is why litho and veraPDF both report an
// empty catalog /Lang that the fixer, asking the lenient question, would
// never replace.
//
// The WTPDF levels adopt ISO 14289-2 and state 8.4.4 with it, so they
// require a declared language too. Asking [compliance.IsPDFUA] rather than
// testing the string keeps that true for every profile built on ISO 14289:
// a "PDF/UA" prefix test left the marked-content language fix dark under a
// WTPDF run.
//
// # Corpus evidence
//
//   - verapdf PDF_UA-1__7.2-t29-fail-n: litho and veraPDF both report its
//     empty catalog /Lang, while the fixer asking the lenient question
//     replaced nothing.
//   - All corpora: a corpus differential caught the "PDF/UA" prefix test
//     under a WTPDF run as one fewer file repaired.
func requiresDeclaredLang(profile string) bool {
	return compliance.IsPDFUA(profile)
}

// langUnknown reports whether obj resolves to the empty language tag.
func langUnknown(ctx context.Context, doc *document.Document, obj ast.PdfObject) bool {
	s, err := document.ResolveString(ctx, doc, obj)
	if err != nil {
		return false
	}
	return strings.TrimSpace(document.DecodePdfString(s)) == ""
}

// langTagValid reports whether obj resolves to a valid (or absent) language tag.
// An unresolvable value is treated as valid so the fixer never alters what it
// cannot read. DecodePdfString handles UTF-16/hex string forms. Under PDF/UA
// (ua) a non-empty value is judged as written, exactly as the validator judges
// it ([compliance.IsValidUALangTag]); an empty one is left to langUnknown.
func langTagValid(ctx context.Context, doc *document.Document, obj ast.PdfObject, ua bool) bool {
	s, err := document.ResolveString(ctx, doc, obj)
	if err != nil {
		return true
	}
	if ua && strings.TrimSpace(document.DecodePdfString(s)) != "" {
		return compliance.IsValidUALangTag(s)
	}
	return compliance.IsValidLangTag(document.DecodePdfString(s))
}

// repairStructElemLangs walks the logical structure tree from the catalog's
// StructTreeRoot and strips every invalid /Lang it finds: on the StructTreeRoot
// itself, on indirect structure elements, and on inline (direct-dict) structure
// elements nested in a /K array. It then does the same for the elements the
// /ParentTree maps an object's /StructParent to (see [langRepair.parentTree]),
// which the tree need not reach. It returns the number of /Lang entries
// removed.
func repairStructElemLangs(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, catalogDict ast.PdfDict, requireDeclared bool) int {
	stObj, ok := catalogDict["StructTreeRoot"]
	if !ok {
		return 0
	}
	stDict := liveDictValue(ctx, alloc, doc, stObj)
	if stDict == nil {
		return 0
	}
	r := &langRepair{alloc: alloc, doc: doc, requireDeclared: requireDeclared, visited: make(map[int]bool)}
	// A StructTreeRoot written inline has no object number to write a repair
	// of its own /Lang or /K back to, so only the /ParentTree walk reaches
	// its elements.
	if stRef, isRef := stObj.(ast.PdfIndirectRef); isRef {
		r.owners(ctx, stRef)
	}
	r.parentTree(ctx, stDict)
	return r.count
}

// langRepair strips the invalid /Lang entries of a structure tree.
type langRepair struct {
	alloc *writer.ObjAllocator
	doc   *document.Document
	// requireDeclared refuses the empty tag, which declares the language
	// unknown (see [requiresDeclaredLang]).
	requireDeclared bool
	// visited marks the elements written as objects of their own the repair
	// read, each once.
	visited map[int]bool
	// count is the number of /Lang entries removed.
	count int
}

// parentTree strips every invalid /Lang from the structure elements
// the /ParentTree of the structure tree root stDict maps an object's
// /StructParent key to, and from their inline descendants, skipping the ones
// r read already.
//
// ISO 32000-1, 14.7.4.4 makes such a value an indirect reference to the one
// element enclosing the object, where the key of a content stream's
// /StructParents maps to an array of them, so every value of the tree that
// resolves to a dictionary is one. The rules on /Lang judge the element an
// annotation or a form field names that way whether or not the structure tree
// reaches it (ISO 14289-1, 7.2 t29, ISO 14289-2, 8.4.4 t2, ISO 19005-1, 6.8.4
// t1, ISO 19005-2 and -3, 6.7.4 t1, as veraPDF reads them through
// GFPDAnnot.getLang and GFPDFormField.getLang), so the tree walk alone left
// their tags in the output. The element of a form XObject's /StructParent is
// repaired as well: an invalid tag serves no reader. An element written
// inline in the /ParentTree, which 14.7.4.4 does not allow, has no object
// number to write back and stays as it is.
//
// The /ParentTree is read as the fixers ahead of this one left it: the
// structural fixers that register /ParentTree entries write a flat /Nums back
// on the root, or at the tree's own object number.
//
// # Corpus evidence
//
//   - litho/pdf annotlang_ua1.pdf: the elements of two of its annotations sit
//     outside the structure tree, one tagged en_US and one with an empty
//     tag. Each kept its finding after a remediation at PDF/UA-1, PDF/UA-2
//     and WTPDF, and the first after one at PDF/A-1a and PDF/A-2a, default
//     and aggressive. None is left now, and nothing else moves.
//   - All corpora: 11 files map an element holding /Lang through their
//     /ParentTree, and none writes an element inline there. Only
//     annotlang_ua1.pdf holds a tag PDF/UA refuses, and the outputs of the
//     other 10 do not change at those five profiles.
func (r *langRepair) parentTree(ctx context.Context, stDict ast.PdfDict) {
	tree, ok := stDict["ParentTree"]
	if !ok {
		return
	}
	if ref, isRef := tree.(ast.PdfIndirectRef); isRef {
		live := resolveFromAllocOrDoc(ctx, r.alloc, r.doc, ref)
		if live == nil {
			return
		}
		tree = live
	}
	var elems []ast.PdfIndirectRef
	err := document.WalkNumberTree(ctx, r.doc, tree, func(int) {}, func(_ int, value ast.PdfObject) {
		if ref, isRef := value.(ast.PdfIndirectRef); isRef && ref.ObjectNum > 0 {
			elems = append(elems, ref)
		}
	})
	if err != nil {
		r.doc.Logger.Debug("remediation: catalog-lang cannot walk the whole /ParentTree", "error", err)
	}
	// A reference to an array, a content stream's entry written as an object
	// of its own, resolves to no dictionary and is skipped.
	r.owners(ctx, elems...)
}

// owners repairs the structure objects refs name and those their /K reach: the
// /Lang of each, plus those of the inline-dict descendants reachable through
// its /K that are not themselves indirect objects. An owner is written back
// only when one of them changed, keeping the output deterministic and
// untouched objects stable.
func (r *langRepair) owners(ctx context.Context, refs ...ast.PdfIndirectRef) {
	treewalk.Walk(ctx, func(s *treewalk.Stack[ast.PdfIndirectRef], ref ast.PdfIndirectRef) bool {
		if ref.ObjectNum == 0 || document.VisitedBefore(ref, r.visited) {
			return true
		}
		if elem := resolveFromAllocOrDoc(ctx, r.alloc, r.doc, ref); elem != nil {
			if repaired, changed := r.element(ctx, s, elem); changed {
				r.alloc.AllocAt(ref.ObjectNum, repaired)
			}
		}
		return true
	}, refs...)
}

// element returns the structure element elem without its invalid /Lang and
// those of its inline descendants, and whether anything changed. It pushes the
// indirect elements its /K names. The document's parsed objects are never
// mutated in place.
func (r *langRepair) element(ctx context.Context, s *treewalk.Stack[ast.PdfIndirectRef], elem ast.PdfDict) (ast.PdfDict, bool) {
	out := maps.Clone(elem)
	changed := removeInvalidLang(ctx, r.doc, out, r.requireDeclared)
	if changed {
		r.count++
	}
	if k, kChanged := r.kids(ctx, s, elem["K"]); kChanged {
		out["K"] = k
		changed = true
	}
	return out, changed
}

// kids returns the /K value kObj with invalid /Lang stripped from every inline
// (direct-dict) structure element it contains, and whether anything changed. A
// container is copied only when a descendant changed (copy-on-write), so an
// unchanged subtree is shared. Indirect children are pushed as owners of their
// own and left as references.
func (r *langRepair) kids(ctx context.Context, s *treewalk.Stack[ast.PdfIndirectRef], kObj ast.PdfObject) (ast.PdfObject, bool) {
	switch v := kObj.(type) {
	case ast.PdfArray:
		var out ast.PdfArray
		for i, item := range v {
			if repaired, changed := r.kids(ctx, s, item); changed {
				if out == nil {
					out = slices.Clone(v)
				}
				out[i] = repaired
			}
		}
		if out != nil {
			return out, true
		}
	case ast.PdfIndirectRef:
		s.Push(v)
	case ast.PdfDict:
		if repaired, changed := r.element(ctx, s, v); changed {
			return repaired, true
		}
	}
	return kObj, false
}

// removeInvalidLang strips an invalid /Lang from a mutable structure dict,
// returning whether it removed one. A valid or absent /Lang is left intact. The
// caller owns dict (a fresh copy), so the document's parsed objects are never
// mutated in place.
func removeInvalidLang(ctx context.Context, doc *document.Document, dict ast.PdfDict, requireDeclared bool) bool {
	langObj, ok := dict["Lang"]
	if !ok {
		return false
	}
	// An empty tag means "unknown" (ISO 32000-1, 14.9.2). PDF/UA does not
	// accept that answer, so under those profiles it is stripped like any
	// other unusable value and the element inherits a declared ancestor.
	if langTagValid(ctx, doc, langObj, requireDeclared) && (!requireDeclared || !langUnknown(ctx, doc, langObj)) {
		return false
	}
	delete(dict, "Lang")
	return true
}
