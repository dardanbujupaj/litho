package remediation

import (
	"context"
	"fmt"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// matchStructParent matches the PDF/UA structure-element /P (parent) presence
// violations: ISO 14289-1 §7.1 t12 and ISO 14289-2 §8.2.1 t2. Both require every
// structure element dictionary to carry a /P entry pointing at its parent node.
func matchStructParent(v compliance.Violation) bool {
	switch {
	case v.Rule.Specification == "ISO_14289_1" && v.Rule.Clause == "7.1" && v.Rule.TestNumber == 12:
		return true
	case v.Rule.Specification == "ISO_14289_2" && v.Rule.Clause == "8.2.1" && v.Rule.TestNumber == 2:
		return true
	}
	return false
}

// fixStructParent adds the required /P (parent) entry to every structure element
// that lacks one. The correct value is unambiguous: a structure element's parent
// is the node that references it through /K, which the fixer already holds while
// walking down from the StructTreeRoot. The repair is therefore deterministic and
// lossless, adds only a structural back-pointer (ISO 32000-2:2020 Table 323), and
// never changes what renders, so it is registered as safetyStructural and runs in
// every mode.
//
// Only indirectly-referenced elements are repaired, since an object number is
// needed to queue the replacement; a rare inline structure element (a bare dict
// embedded in a parent's /K) is left untouched rather than risk rewriting its
// container incorrectly. Children are matched to the detection walk exactly: a /K
// item is a structure element only when it carries an /S (structure type) key,
// which excludes marked-content references, object references, and MCID integers.
func fixStructParent(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, _ []compliance.Violation, _ string) ([]string, error) {
	catalogRef, ok := catalogRefForFixer(ctx, doc)
	if !ok {
		return nil, nil
	}
	catalogDict := resolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	if catalogDict == nil {
		return nil, nil
	}
	stRef, ok := catalogDict["StructTreeRoot"].(ast.PdfIndirectRef)
	if !ok || stRef.ObjectNum == 0 {
		return nil, nil
	}
	stDict := resolveFromAllocOrDoc(ctx, alloc, doc, stRef)
	if stDict == nil {
		return nil, nil
	}

	type listed struct{ ref, parent ast.PdfIndirectRef }
	visited := map[int]bool{stRef.ObjectNum: true}
	added := 0
	push := func(s *treewalk.Stack[listed], parent ast.PdfIndirectRef, kObj ast.PdfObject) {
		for _, ref := range indirectStructKids(ctx, doc, kObj, visited) {
			if ref.ObjectNum != stRef.ObjectNum {
				s.Push(listed{ref: ref, parent: parent})
			}
		}
	}
	treewalk.Walk(ctx, func(s *treewalk.Stack[listed], at listed) bool {
		if at.ref == stRef {
			push(s, stRef, stDict["K"])
			return true
		}
		if document.VisitedBefore(at.ref, visited) {
			return true
		}
		child := resolveFromAllocOrDoc(ctx, alloc, doc, at.ref)
		if child == nil {
			return true
		}
		if _, hasS := child["S"]; !hasS {
			return true // Marked-content ref, object ref, or MCID: not a structure element.
		}
		if _, hasP := child["P"]; !hasP {
			patched := maps.Clone(child)
			patched["P"] = at.parent
			alloc.AllocAt(at.ref.ObjectNum, patched)
			added++
		}
		push(s, at.ref, child["K"])
		return true
	}, listed{ref: stRef, parent: stRef})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if added == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("added /P parent entry to %d structure element(s)", added)}, nil
}
