package compliance

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// checkAnnotationNesting validates PDF/UA-1 §7.18.x annotation nesting rules:
//   - §7.18.1 t01: Non-exempt annotations must be nested within an Annot tag
//   - §7.18.2 t01: TrapNet annotations are forbidden
//   - §7.18.4 t01: Widget annotations must be nested within a Form tag
//   - §7.18.5 t01: Link annotations must be nested within a Link tag
//   - §7.18.8 t01: PrinterMark annotations must NOT be in the logical structure
//
// # Corpus evidence
//
//   - litho/pdf annotstruct_ua2: its two Popups both carry a /Parent, and veraPDF
//     reports §7.18.1 t1 on the unnested one.
func checkAnnotationNesting(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	if profile != "PDF/UA-1" {
		return nil
	}

	// The rules judge an annotation by the structure element enclosing it, which
	// ISO 32000-1, 14.7.4.4 records in the structure parent tree under the
	// annotation's /StructParent key. veraPDF's GFPDAnnot.getParentDictionary
	// reads that entry and nothing else, so an annotation that an OBJR references
	// but that carries no /StructParent has no enclosing element at all.
	treeRoot, err := document.ResolveDict(ctx, doc, catalog["StructTreeRoot"])
	if err != nil {
		doc.Logger.Debug("compliance.accessibility: cannot resolve structure tree root", "error", err)
	}
	typeState := &walkState{doc: doc, roleMap: buildRoleMapIndex(ctx, doc, treeRoot)}

	var results []Violation

	// Each annotation is judged in the unit veraPDF judges it in
	// ([judgedAnnotations]): an annotation object two pages list fails its
	// rules once, and the page listing it first decides its crop box.
	for _, pa := range judgedAnnotations(ctx, doc, collectPageObjects(ctx, doc, catalog)) {
		if ctx.Err() != nil {
			return results
		}
		annot := pa.annot
		subtype, _ := document.ResolveName(ctx, doc, annot["Subtype"])

		// Skip hidden or outside-crop-box annotations (all rules share these exemptions).
		if isAnnotHidden(ctx, doc, annot) || isAnnotOutsideCropBox(ctx, doc, annot, pa.page) {
			continue
		}

		// A Popup is not exempt, with or without a /Parent. ISO 14289-1
		// §7.18.1 t1 excludes only Widget, PrinterMark and Link, and
		// veraPDF follows the clause: it reports an unnested Popup that
		// carries a /Parent. litho used to exempt a parented Popup as
		// auxiliary to its markup annotation, which the clause does not say.

		parentType, nestType := annotStructParentTypes(ctx, typeState, treeRoot, annot)
		parentArg, standardArg := annotNestingValues(ctx, doc, treeRoot, annot, parentType, nestType)

		switch subtype {
		case "TrapNet":
			// §7.18.2: TrapNet annotations are forbidden.
			results = append(results, fail(Rule_14289_1_7_18_2_t01,
				"TrapNet annotation exists")...)
			// §7.18.1 t01: TrapNet is not exempt from the Annot-nesting
			// requirement; veraPDF exempts only Widget, PrinterMark and Link.
			if nestType != "Annot" {
				results = append(results, locatedAt(withValues(failf(Rule_14289_1_7_18_1_t01,
					"%s annotation nested within %s instead of Annot", subtype, nestingDesc(nestType)), nameEntryValue(annot, "Subtype"), parentArg, standardArg), "")...)
			}

		case "PrinterMark":
			// §7.18.8: PrinterMark must NOT be in logical structure. veraPDF
			// tests structParentType, the enclosing element's /S as written.
			if parentType != "" {
				results = append(results, fail(Rule_14289_1_7_18_8_t01,
					"PrinterMark annotation is included in logical structure")...)
			}

		case "Widget":
			// §7.18.4: Widget must be nested within Form tag.
			if nestType != "Form" {
				results = append(results, locatedAt(withValues(failf(Rule_14289_1_7_18_4_t01,
					"Widget annotation nested within %s instead of Form", nestingDesc(nestType)), parentArg, standardArg), "")...)
			}

		case "Link":
			// §7.18.5: Link must be nested within Link tag.
			if nestType != "Link" {
				results = append(results, locatedAt(withValues(failf(Rule_14289_1_7_18_5_t01,
					"Link annotation nested within %s instead of Link", nestingDesc(nestType)), parentArg, standardArg), "")...)
			}

		default:
			// §7.18.1: All other annotations must be nested within Annot tag.
			if nestType != "Annot" {
				results = append(results, locatedAt(withValues(failf(Rule_14289_1_7_18_1_t01,
					"%s annotation nested within %s instead of Annot", subtype, nestingDesc(nestType)), nameEntryValue(annot, "Subtype"), parentArg, standardArg), "")...)
			}
		}
	}

	return results
}

// annotNestingValues returns the structParentType and
// structParentStandardType message arguments of an annotation whose
// enclosing element is of type parentType and standard type nestType
// ([annotStructParentTypes]): both null for an annotation with no
// enclosing element, both the type for an element of a standard type, and
// values [argumentText] refuses for a role-mapped type or an element with
// no /S, which no veraPDF report shows.
func annotNestingValues(ctx context.Context, doc *document.Document, treeRoot, annot ast.PdfDict, parentType ast.PdfName, nestType string) (parent, standard any) {
	if annotStructParent(ctx, doc, treeRoot, annot) == nil {
		return nil, nil
	}
	if parentType != "" && string(parentType) == nestType {
		return parentType, parentType
	}
	return unstated{}, unstated{}
}

// nestingDesc returns a human-readable description for the annotation's
// enclosing structure element standard type, or "Artifact" if not in structure.
func nestingDesc(stdType string) string {
	if stdType == "" {
		return "Artifact"
	}
	return stdType
}

// checkPDFUA1FormRole validates ISO 14289-1 §7.18.4 t2: a Form structure
// element that omits a PrintField Role attribute (ISO 32000-1 Table 348) shall
// have exactly one child, an object reference identifying the widget annotation.
// veraPDF keys this on the SEForm structure element (test
// "roleAttribute != null || hasOneInteractiveChild == true"), so a Form with a
// PrintField Role attribute, or whose only child is a single widget object
// reference, is conformant and does not fire.
func checkPDFUA1FormRole(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	if profile != "PDF/UA-1" {
		return nil
	}
	treeRoot, err := document.ResolveDict(ctx, doc, catalog["StructTreeRoot"])
	if err != nil || treeRoot == nil {
		return nil
	}
	results := newViolationSink(ctx)
	// veraPDF builds SEForm from the standard type the role map resolves to
	// (GFSEFactory.createTypedStructElem), so a name mapped to Form is a Form and
	// a Form the role map remaps is not. Measured against veraPDF with both.
	typeState := &walkState{doc: doc, roleMap: buildRoleMapIndex(ctx, doc, treeRoot), classMap: structClassMap(ctx, doc, treeRoot)}
	walkStructureElements(ctx, doc, treeRoot, func(elem ast.PdfDict, path *treewalk.Path) {
		typeName, _ := document.ResolveName(ctx, doc, elem["S"])
		if iso32005Key(ctx, typeState, elem, typeName) != "Form" {
			return
		}
		if formHasPrintFieldRole(ctx, typeState, elem) || formHasOneInteractiveChild(ctx, doc, elem) {
			return
		}
		results.addf(Rule_14289_1_7_18_4_t02,
			"Form element at %s omits a Role attribute and does not have exactly one widget child", path)
	})
	return results.violations()
}

// formHasPrintFieldRole reports whether a Form structure element carries a
// PrintField /Role attribute (ISO 32000-1, Table 348), which satisfies veraPDF's
// roleAttribute != null. veraPDF reads it with AttributeHelper.getRole, a
// PrintField-owned name taken from /A and then from the classes /C names in the
// /ClassMap, without inheritance: a /Role written as null or as a string is
// absent, and one a class supplies counts. Measured against veraPDF on each.
func formHasPrintFieldRole(ctx context.Context, state *walkState, elem ast.PdfDict) bool {
	return ownedAttributeName(ctx, state.doc, elem["A"], "PrintField", "Role") != "" ||
		classAttributeName(ctx, state, elem["C"], "PrintField", "Role") != ""
}

// formHasOneInteractiveChild reports whether a Form structure element's /K
// resolves to exactly one child that is an object reference identifying a widget
// annotation (veraPDF hasOneInteractiveChild). A Form with multiple children, or
// a single non-widget child, does not satisfy it.
func formHasOneInteractiveChild(ctx context.Context, doc *document.Document, elem ast.PdfDict) bool {
	kObj, ok := elem["K"]
	if !ok {
		return false
	}
	if arr, err := document.ResolveArray(ctx, doc, kObj); err == nil {
		return len(arr) == 1 && isWidgetOBJR(ctx, doc, arr[0])
	}
	return isWidgetOBJR(ctx, doc, kObj)
}

// annotStructParentTypes returns the /S of the structure element enclosing an
// annotation and the standard type that element stands for, both "" when the
// annotation has no enclosing element.
//
// The element is the one [annotStructParent] finds. Its standard type is
// resolved as veraPDF's PDStructElem.getStructureElementStandardType resolves
// it for ISO 32000-1: the role map applies before the standard-name test, so a
// standard type the role map remaps no longer stands for itself.
func annotStructParentTypes(ctx context.Context, state *walkState, treeRoot, annot ast.PdfDict) (ast.PdfName, string) {
	elem := annotStructParent(ctx, state.doc, treeRoot, annot)
	if elem == nil {
		return "", ""
	}
	typeName, _ := document.ResolveName(ctx, state.doc, elem["S"])
	if typeName == "" {
		return "", ""
	}
	return typeName, string(iso32005StandardName(ctx, state, elem, typeName))
}

// checkPDFUA2AnnotStructNesting validates PDF/UA-2 annotation-in-structure
// nesting rules that depend on the enclosing element's namespace-resolved type:
//   - §8.9.2.3 t1: a markup annotation shall be enclosed by an Annot element.
//   - §8.10.1 t1: a field widget annotation shall be enclosed by a Form element.
//   - §8.9.2.4.16 t1: a Watermark annotation used as real content shall be
//     enclosed by an Annot element.
//   - §8.2.5.20 t1: a Link annotation shall be enclosed by a Link or Reference
//     element.
//
// Each of these rules is gated on veraPDF's structParentType,
// structParentStandardType and isArtifact, all read from the element the
// annotation's /StructParent names in the structure parent tree
// ([annotStructParent]). Clause 8.9 exempts artifacts from the structure
// requirements, so an annotation with no such element, or whose element or one
// of its ancestors is an Artifact, is out of scope. An OBJR that references the
// annotation does not bring it into scope.
//
// veraPDF 1.30.2 states that gate on §8.9.2.3 t1 and §8.2.5.20 t1 as well
// (PDFUA-2-ISO32005.xml: "|| structParentType == null || isArtifact ==
// true"). The PDF/UA-2 profile of veraPDF 1.30.1 tested the enclosing type
// alone and reported every markup or Link annotation outside the structure
// tree, while its WTPDF profiles already carried the gate. litho follows the
// clause and the current profile, so the 1.30.1 goldens diverge on every such
// annotation.
//
// It also judges §8.2.5.20 t2 (Link annotations that target different
// locations shall be in separate structure elements), which the validation
// profile tests on every Link annotation without those gates
// ([linkTargetConflict]).
//
// # Corpus evidence
//
//   - verapdf: the 1.30.1 goldens report §8.9.2.3 t1 on 103 files and
//     §8.2.5.20 t1 on 4 at PDF/UA-2, each an annotation no structure element
//     encloses (none of the 107 files has a structure tree). veraPDF 1.30.2
//     reports neither rule on any of them, and the goldens stay at 1.30.1.
func checkPDFUA2AnnotStructNesting(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	if PDFUAPart(profile) != 2 {
		return nil
	}
	treeRoot, err := document.ResolveDict(ctx, doc, catalog["StructTreeRoot"])
	if err != nil || treeRoot == nil {
		return nil
	}
	r := newNSRoleResolver(ctx, doc, treeRoot)

	var results []Violation
	linkTargets := make(map[int]map[string]bool)
	// Each annotation is judged in the unit veraPDF judges it in
	// ([judgedAnnotations]): an annotation object two pages list fails its
	// rules once.
	for _, pa := range judgedAnnotations(ctx, doc, collectPageObjects(ctx, doc, catalog)) {
		if ctx.Err() != nil {
			return results
		}
		annot := pa.annot
		subtype, _ := document.ResolveName(ctx, doc, annot["Subtype"])
		if subtype == "Link" && linkTargetConflict(ctx, doc, treeRoot, annot, linkTargets) {
			results = append(results, fail(Rule_14289_2_8_2_5_20_t02,
				"Link annotation shares its structure element with a Link annotation targeting a different structure destination")...)
		}
		parent, underArtifact := annotStructScope(ctx, doc, treeRoot, r, annot)
		if parent == nil || underArtifact {
			continue
		}
		parentType, _ := document.ResolveName(ctx, doc, parent["S"])
		// structParentStandardType is null for a type that resolves to no
		// standard type, which matches none of the required types.
		stdType, _, _ := r.elementStandardType(ctx, doc, parent)
		encl := stdType
		if encl == "" {
			encl = string(parentType)
		}
		if markupAnnotationSubtypes[subtype] {
			if stdType != "Annot" {
				results = append(results, failf(Rule_14289_2_8_9_2_3_t01,
					"%s markup annotation enclosed by %s instead of Annot", subtype, encl)...)
			}
			continue
		}

		switch subtype {
		case "Widget":
			// A field widget, as veraPDF's isFieldWidget decides (isFieldWidget).
			if isFieldWidget(ctx, doc, annot) && stdType != "Form" {
				results = append(results, failf(Rule_14289_2_8_10_1_t01,
					"field Widget annotation enclosed by %s instead of Form", encl)...)
			}
		case "Watermark":
			if stdType != "Annot" {
				results = append(results, failf(Rule_14289_2_8_9_2_4_16_t01,
					"Watermark annotation enclosed by %s instead of Annot", encl)...)
			}
		case "Link":
			if stdType != "Link" && stdType != "Reference" {
				results = append(results, failf(Rule_14289_2_8_2_5_20_t01,
					"Link annotation enclosed by %s instead of Link or Reference", encl)...)
			}
		}
	}
	return results
}

// annotStructScope returns the structure element enclosing an annotation and
// whether that element sits under an Artifact, the two facts ISO 14289-2 gates
// its annotation rules on. The element is nil when veraPDF's structParentType
// is null: the annotation has no /StructParent, the structure parent tree has
// no entry for it, or the entry's element carries no /S. underArtifact is
// veraPDF's isArtifact for that element, see [structElemUnderArtifact].
func annotStructScope(ctx context.Context, doc *document.Document, treeRoot ast.PdfDict, r *nsRoleResolver, annot ast.PdfDict) (parent ast.PdfDict, underArtifact bool) {
	parent = annotStructParent(ctx, doc, treeRoot, annot)
	if parent == nil {
		return nil, false
	}
	if sType, _ := document.ResolveName(ctx, doc, parent["S"]); sType == "" {
		return nil, false
	}
	return parent, structElemUnderArtifact(ctx, doc, r, parent)
}

// structElemUnderArtifact reports whether a structure element, or any ancestor
// its /P chain reaches, stands for the standard type Artifact. It mirrors
// veraPDF's GFPDAnnot.getisArtifact, which climbs from the element enclosing an
// annotation; ISO 14289-2, 8.9 exempts artifacts from the structure
// requirements.
func structElemUnderArtifact(ctx context.Context, doc *document.Document, r *nsRoleResolver, elem ast.PdfDict) bool {
	return climbParents(ctx, doc, r.underArtifact, elem, func(cur ast.PdfDict) (artifact, ok bool) {
		stdType, _, ok := r.elementStandardType(ctx, doc, cur)
		ok = ok && stdType == "Artifact"
		return ok, ok
	}, false)
}

// LoadRoleMap loads the /RoleMap dictionary from the structure tree root. It is
// exported so a remediation fixer resolves a structure element's standard type
// exactly as the validator does, rather than re-deriving the mapping and risking
// drift.
func LoadRoleMap(ctx context.Context, doc *document.Document, structTreeRoot ast.PdfDict) map[ast.PdfName]ast.PdfName {
	rmObj, ok := structTreeRoot["RoleMap"]
	if !ok {
		return nil
	}
	rm, err := document.ResolveDict(ctx, doc, rmObj)
	if err != nil || rm == nil {
		return nil
	}
	mapping := make(map[ast.PdfName]ast.PdfName, len(rm))
	for key, val := range rm {
		targetName, err := document.ResolveName(ctx, doc, val)
		if err == nil && targetName != "" {
			mapping[key] = targetName
		}
	}
	return mapping
}
