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

// matchSignatureStrip matches the signed-revision ByteRange coverage
// rules (ISO 19005-2/3 §6.4.3 t1). Any update after signing breaks the
// coverage, so a remediated signed document can only reach full
// compliance by dropping the now-invalidated signature.
func matchSignatureStrip(v compliance.Violation) bool {
	return v.Rule == compliance.Rule_19005_2_6_4_3_t01 || v.Rule == compliance.Rule_19005_3_6_4_3_t01
}

// fixSignatureStrip removes the /V signature value from signed
// signature fields, or from the field above that states the value when one
// inherits it: /FT and /V are both inheritable (ISO 32000-1, 12.7.3.1, Table
// 220). The field and its widget stay, so page layout is untouched, but the
// cryptographic signature is destroyed: this runs only in aggressive mode
// (PreserveContent == false). Standard mode keeps the honest §6.4.3 residual
// instead.
func fixSignatureStrip(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, opts Options, _ []compliance.Violation, _ string) ([]string, error) {
	if opts.PreserveContent {
		return nil, nil
	}
	catalogRef, ok := catalogRefForFixer(ctx, doc)
	if !ok {
		return nil, nil
	}
	catalogDict := resolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	if catalogDict == nil {
		return nil, nil
	}
	acroForm, err := document.ResolveDict(ctx, doc, catalogDict["AcroForm"])
	if err != nil || acroForm == nil {
		return nil, nil //nolint:nilerr // An unresolvable /AcroForm is null (ISO 32000-1, 7.3.10): no signature field to strip.
	}
	fields, err := document.ResolveArray(ctx, doc, acroForm["Fields"])
	if err != nil {
		return nil, nil //nolint:nilerr // An unresolvable /Fields is null (ISO 32000-1, 7.3.10): no signature field to strip.
	}

	// listed is a field with what it inherits: its type, and the number of the
	// field that states its signature, 0 for none.
	type listed struct {
		obj   ast.PdfObject
		ft    ast.PdfName
		value int
	}
	push := func(s *treewalk.Stack[listed], kids ast.PdfArray, ft ast.PdfName, value int) {
		for _, kid := range kids {
			s.Push(listed{kid, ft, value})
		}
	}
	count := 0
	seen := make(map[int]bool)
	treewalk.Walk(ctx, func(s *treewalk.Stack[listed], at listed) bool {
		if at.obj == nil {
			push(s, fields, "", 0)
			return true
		}
		ref, isRef := at.obj.(ast.PdfIndirectRef)
		if !isRef || document.VisitedBefore(ref, seen) {
			return true
		}
		field := resolveFromAllocOrDoc(ctx, alloc, doc, ref)
		if field == nil {
			return true
		}
		if ft, err := document.ResolveName(ctx, doc, field["FT"]); err == nil && ft != "" {
			at.ft = ft
		}
		if sig, err := document.ResolveDict(ctx, doc, field["V"]); err == nil && sig != nil {
			at.value = ref.ObjectNum
		}
		if at.ft == "Sig" && at.value != 0 {
			holder := ast.PdfIndirectRef{ObjectNum: at.value}
			if signed := resolveFromAllocOrDoc(ctx, alloc, doc, holder); signed["V"] != nil {
				unsigned := maps.Clone(signed)
				delete(unsigned, "V")
				alloc.AllocAt(at.value, unsigned)
				count++
			}
		}
		if kids, err := document.ResolveArray(ctx, doc, field["Kids"]); err == nil && !document.VisitedBefore(field["Kids"], seen) {
			push(s, kids, at.ft, at.value)
		}
		return true
	}, listed{})

	if count == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("removed %d invalidated signature value(s) (aggressive)", count)}, nil
}
