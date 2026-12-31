package compliance

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// ISO/TS 32005 Table 5 inclusion checks for PDF/UA-2. Table 5 is
// normative for PDF/UA-2 structure, so litho runs the generated
// [iso32005Entries] table during the UA-2 structure walk. The entries
// are mechanical: forbidden parent-child pairings, per-parent kid-count
// constraints, and direct-content prohibitions.

// iso32005HnRe matches the numbered heading types the profile abbreviates
// as "Hn" (ISO 32000-2 §14.8.4.6.2 allows unbounded levels in PDF 2.0).
var iso32005HnRe = regexp.MustCompile(`^H[1-9][0-9]*$`)

// iso32005GroupingTypes lists the structure types that are grouping types by
// their type alone, per ISO 32000-2:2020, 14.8.4.4 (Table 364 grouping level),
// plus Art, which ISO 32000-1 Table 333 defines as grouping and role maps carry
// into PDF 2.0 documents. See [iso32005IsGrouping] for the types whose grouping
// role depends on what they contain rather than on their name.
var iso32005GroupingTypes = map[string]bool{
	"Part": true, "Sect": true, "Div": true, "Aside": true,
	"NonStruct": true, "Art": true, "Index": true,
	"TOC": true, "TOCI": true,
}

// iso32005BlockOrGroupingTypes and iso32005BlockOrGroupingOrInlineTypes list the
// structure types ISO 32000-2:2020, 14.8.4 permits at more than one level, so
// whether they group depends on their content. [iso32005IsGrouping] admits both
// sets to its content-dependent test; a type in neither is never grouping.
var iso32005BlockOrGroupingTypes = map[string]bool{
	"BlockQuote": true, "Caption": true, "Title": true,
}

var iso32005BlockOrGroupingOrInlineTypes = map[string]bool{
	"Annot": true, "Artifact": true, "BibEntry": true, "Code": true,
	"FENote": true, "Figure": true, "Form": true, "Link": true,
	"Note": true, "Private": true, "Quote": true, "Reference": true,
}

// iso32005InlineTypes lists the structure types ISO 32000-2:2020, 14.8.4.6
// defines as inline-level. An inline kid keeps its parent out of the grouping
// role: an element mixing inline children is being used as content, not as a
// container.
var iso32005InlineTypes = map[string]bool{
	"Em": true, "RB": true, "RP": true, "RT": true, "Ruby": true,
	"Span": true, "Strong": true, "Sub": true, "Warichu": true,
	"WP": true, "WT": true,
}

// iso32005IsGrouping reports whether an element stands in the grouping role the
// Table 5 isGrouping tests ask about. Several types are grouping only by use:
// ISO 32000-2:2020, 14.8.4.2 lets Link, Annot, Reference, Form and their kin sit
// at block or inline level, so the same type groups in one document and carries
// content in another. Deciding on the type name alone answers both the
// "shall contain at most one" and the "shall not contain" halves of a Table 5
// row wrongly: litho reported Table 5. Link-Caption test 2 for a Link holding a
// single empty Caption, where veraPDF reported nothing, and missed test 1 for a
// Link holding two, which veraPDF reports.
//
// veraPDF 1.30 computes the same property in GFPDStructElem.getisGrouping, and
// this mirrors it: a type that groups by name always groups; a type that can
// only be block or inline never does; anything else groups when it holds no
// direct content and no inline child.
func iso32005IsGrouping(key string, hasContent bool, kidKeys []string) bool {
	if key == "" {
		return false
	}
	if iso32005GroupingTypes[key] {
		return true
	}
	if !iso32005BlockOrGroupingTypes[key] && !iso32005BlockOrGroupingOrInlineTypes[key] {
		return false
	}
	if hasContent {
		return false
	}
	for _, kid := range kidKeys {
		if iso32005InlineTypes[kid] {
			return false
		}
	}
	return true
}

// iso32005PassThroughTypes lists the structure types Table 5 looks through
// when it determines an element's parent, kids, and direct content. Table 5
// declares no row for Part, Div, or NonStruct, so none of the three constrains
// what it contains; ISO 32000-2:2020, 14.8.4.4 defines all three as pure
// grouping wrappers whose descendants carry the structural meaning. Table 5
// therefore judges a wrapped element against the nearest enclosing element the
// matrix does constrain, and judges a wrapper's kids as kids of that element.
// veraPDF 1.30 encodes the identical set in PDStructElem.isPassThroughTag and
// applies it to parentStandardType, kidsStandardTypes, and hasContentItems.
// Private is deliberately absent: Table 5 constrains it no more than the other
// three, but its contents are private to one producer, so they are not
// reattributed to the enclosing element.
var iso32005PassThroughTypes = map[string]bool{
	"NonStruct": true, "Div": true, "Part": true,
}

// kidStep is one entry of a /K [lookThrough] has still to read, below depth
// wrappers.
type kidStep struct {
	obj     ast.PdfObject
	inArray bool
	depth   int
}

// lookThrough calls kid with each entry of elem's /K, resolved, in order. kid
// returns the entry when it is a wrapper to look through, one of
// [iso32005PassThroughTypes], whose own entries then come in its place, and nil
// otherwise. Each wrapper, and each /K array written as an object of its own,
// is expanded once: a wrapper listed twice, or direct wrappers that each name
// their own /K array again, would otherwise fan out 2^depth. A structure tree
// is a strict tree (ISO 32000-1, 14.7.2), so no well-formed one lists a wrapper
// twice.
//
// The wrappers below one element that is no wrapper are read for no other, so
// a walk that looks through every such element reads each once. A walk that
// looks through the wrappers themselves reads a chain of them once for each,
// and passes steps to bound that; lookThrough returns false when steps, or
// ctx, stopped it short.
func lookThrough(ctx context.Context, doc *document.Document, elem ast.PdfDict, steps *deepSteps, kid func(item ast.PdfObject) ast.PdfDict) bool {
	kObj, ok := elem["K"]
	if !ok {
		return true
	}
	expanded := make(map[int]bool)
	return treewalk.Walk(ctx, func(s *treewalk.Stack[kidStep], at kidStep) bool {
		if !at.inArray {
			if items, err := document.ResolveArray(ctx, doc, at.obj); err == nil {
				if !document.VisitedBefore(at.obj, expanded) {
					for _, item := range items {
						s.Push(kidStep{obj: item, inArray: true, depth: at.depth})
					}
				}
				return true
			}
		}
		if steps != nil && !steps.allow(ctx, at.depth, "Div, Part and NonStruct structure elements nested") {
			return false
		}
		item, err := document.ResolveObject(ctx, doc, at.obj)
		if err != nil || item == nil {
			return true
		}
		wrapper := kid(item)
		if wrapper == nil || document.VisitedBefore(at.obj, expanded) {
			return true
		}
		if kids, ok := wrapper["K"]; ok {
			s.Push(kidStep{obj: kids, depth: at.depth + 1})
		}
		return true
	}, kidStep{obj: kObj})
}

// Lazily built indexes over the generated table.
var (
	iso32005Once             sync.Once
	iso32005ForbiddenParents map[string]map[string]Rule
	iso32005ParentRules      map[string][]iso32005Entry
)

// iso32005BuildIndexes splits the generated entry table into the two
// lookup directions the walk needs: child → forbidden parents, and
// parent → kid/content constraints.
func iso32005BuildIndexes() {
	iso32005ForbiddenParents = make(map[string]map[string]Rule)
	iso32005ParentRules = make(map[string][]iso32005Entry)
	for _, e := range iso32005Entries {
		switch e.Kind {
		case "forbiddenParent", "forbiddenParentHn":
			child := e.Child
			if iso32005ForbiddenParents[child] == nil {
				iso32005ForbiddenParents[child] = make(map[string]Rule)
			}
			iso32005ForbiddenParents[child][e.Parent] = e.Rule
		default:
			iso32005ParentRules[e.Parent] = append(iso32005ParentRules[e.Parent], e)
		}
	}
}

// iso32005NSPDF17 is the PDF 1.7 standard structure namespace URI
// (ISO 32000-2:2020, 14.8.6). It is the one explicit namespace whose
// elements still resolve through the structure tree root's legacy /RoleMap.
const iso32005NSPDF17 = "http://iso.org/pdf/ssn"

// iso32005Ref is a structure type together with the namespace it was
// declared in. ns is the resolved /NS dictionary and is nil for a legacy
// element that carries no /NS entry; nsNum is its object number, 0 for a
// direct one; uri caches the namespace's /NS string.
type iso32005Ref struct {
	name  ast.PdfName
	ns    ast.PdfDict
	nsNum int
	uri   string
}

// roleKey names a type together with the role map that governs it, for the
// answers [walkState.standardRefs] keeps: two namespace dictionaries can state
// one /NS and map its types apart.
type roleKey struct {
	nsTypeKey
	// nsNum is the object number of the namespace, and rmNum, for a direct
	// one, that of its /RoleMapNS.
	nsNum, rmNum int
}

// roleKey returns the key of r. keyed is false for a namespace with a
// /RoleMapNS that are both direct objects: nothing else names them.
func (r iso32005Ref) roleKey() (k roleKey, keyed bool) {
	k = roleKey{nsTypeKey: r.visitKey(), nsNum: r.nsNum}
	if r.ns == nil || r.nsNum != 0 {
		return k, true
	}
	switch rm := r.ns["RoleMapNS"].(type) {
	case nil:
		k.rmNum = -1
	case ast.PdfIndirectRef:
		k.rmNum = rm.ObjectNum
	default:
		return k, false
	}
	return k, true
}

// standardRef is the standard type a role map chain leads to; ok is false when
// it leads to none.
type standardRef struct {
	iso32005Ref
	ok bool
}

// iso32005Key resolves an element's structure type to its ISO/TS 32005
// Table 5 key. Table 5 governs standard structure types, so a type is first
// mapped to the standard type it stands for (ISO 32000-2:2020, 14.8.6).
// Numbered headings collapse to the profile's "Hn" key. Returns "" when the
// type resolves to no standard type, which skips the Table 5 checks rather
// than guessing: a non-standard element is outside the matrix.
func iso32005Key(ctx context.Context, state *walkState, elem ast.PdfDict, typeName ast.PdfName) string {
	return iso32005Resolve(ctx, state, iso32005RefOf(ctx, state, elem, typeName))
}

// iso32005RefOf pairs a structure type with the namespace dictionary its
// element declares through /NS (ISO 32000-2:2020, 14.8.6).
func iso32005RefOf(ctx context.Context, state *walkState, elem ast.PdfDict, typeName ast.PdfName) iso32005Ref {
	ref := iso32005Ref{name: typeName}
	nsObj, ok := elem["NS"]
	if !ok {
		return ref
	}
	ns, err := document.ResolveDict(ctx, state.doc, nsObj)
	if err != nil || ns == nil {
		state.doc.Logger.Debug("compliance.structure: cannot resolve structure element /NS", "error", err)
		return ref
	}
	ref.ns = ns
	if r, isRef := nsObj.(ast.PdfIndirectRef); isRef {
		ref.nsNum = r.ObjectNum
	}
	if uri, uerr := document.ResolveString(ctx, state.doc, ns["NS"]); uerr == nil {
		ref.uri = string(uri)
	}
	return ref
}

// iso32005Resolve walks the role map to the standard type a structure type
// stands for, mirroring ISO 32000-2:2020, 14.8.6: the mapping is applied
// first, and only a type with no applicable mapping (or one whose chain
// immediately loops back on itself) stands for itself. A standard type that
// IS remapped therefore no longer denotes that standard type; ISO 14289-2
// §8.2.4 t4 reports the forbidden remapping separately, so Table 5 must not
// also judge the element as if the mapping were absent.
func iso32005Resolve(ctx context.Context, state *walkState, ref iso32005Ref) string {
	std, ok := iso32005ResolveRef(ctx, state, ref)
	if !ok {
		return ""
	}
	return iso32005StandardKey(std)
}

// iso32005ResolveRef is [iso32005Resolve] returning the standard type itself,
// in the namespace that defines it, rather than its Table 5 key. ok is false
// when the type stands for no standard type.
func iso32005ResolveRef(ctx context.Context, state *walkState, ref iso32005Ref) (iso32005Ref, bool) {
	return resolveStandardRef(ctx, state, ref, false)
}

// resolveStandardRef walks the role map from ref as [iso32005Resolve] does,
// stopping at the first standard type. The Table 5 lookups accept only the
// types of the two PDF namespaces, while [standsForMathML] sets mathML to accept
// the MathML namespace too, whose every type is standard (ISO 32000-2:2020,
// 14.8.6).
func resolveStandardRef(ctx context.Context, state *walkState, ref iso32005Ref, mathML bool) (iso32005Ref, bool) {
	isStandard := func(r iso32005Ref) bool {
		if mathML {
			return isStandardStructTypeInNS(r.name, r.uri)
		}
		return iso32005StandardKey(r) != ""
	}
	next, ok := iso32005Equivalent(ctx, state, ref)
	if !ok || next.visitKey() == ref.visitKey() {
		return ref, isStandard(ref)
	}
	known := &state.standardRefs
	if mathML {
		known = &state.mathMLRefs
	}
	if *known == nil {
		*known = make(map[roleKey]standardRef)
	}
	std := treewalk.Follow(ctx, *known, next, iso32005Ref.roleKey,
		func(r iso32005Ref) (iso32005Ref, standardRef, bool) {
			if isStandard(r) {
				return iso32005Ref{}, standardRef{r, true}, true
			}
			next, ok := iso32005Equivalent(ctx, state, r)
			return next, standardRef{}, !ok
		}, standardRef{})
	// A chain back to ref closes on a type already visited.
	if !std.ok || std.visitKey() == ref.visitKey() {
		return iso32005Ref{}, false
	}
	return std.iso32005Ref, true
}

// iso32005StandardName returns the standard structure type an element stands
// for, resolved as [iso32005Key] resolves it but with numbered headings kept
// apart (H2 stays H2), or "" when it stands for none.
func iso32005StandardName(ctx context.Context, state *walkState, elem ast.PdfDict, typeName ast.PdfName) ast.PdfName {
	std, ok := iso32005ResolveRef(ctx, state, iso32005RefOf(ctx, state, elem, typeName))
	if !ok {
		return ""
	}
	return std.name
}

// visitKey identifies a type within its namespace for cycle detection.
func (r iso32005Ref) visitKey() nsTypeKey { return nsTypeKey{ns: r.uri, typ: r.name} }

// iso32005Equivalent returns the role-map target of one structure type.
// Per ISO 32000-2:2020, 14.8.6, an element that declares a namespace is
// remapped through that namespace's /RoleMapNS, and the structure tree
// root's legacy /RoleMap applies only to elements in the default namespace
// or in the PDF 1.7 namespace. A namespace that declares a /RoleMapNS
// without an entry for the type therefore has no equivalent at all: the
// legacy /RoleMap does not fill the gap.
func iso32005Equivalent(ctx context.Context, state *walkState, ref iso32005Ref) (iso32005Ref, bool) {
	if ref.ns != nil {
		rmns, err := document.ResolveDict(ctx, state.doc, ref.ns["RoleMapNS"])
		if err != nil || rmns == nil {
			if ref.uri != iso32005NSPDF17 {
				return iso32005Ref{}, false
			}
		} else {
			return iso32005RoleMapNSTarget(ctx, state, rmns[ref.name])
		}
	}
	target, ok := state.roleMap[ref.name]
	if !ok {
		return iso32005Ref{}, false
	}
	return iso32005Ref{name: target}, true
}

// iso32005RoleMapNSTarget reads one /RoleMapNS value, which is either a bare
// name (the target sits in the default namespace) or a [name namespace] pair
// (ISO 32000-2:2020, Table 353).
func iso32005RoleMapNSTarget(ctx context.Context, state *walkState, entry ast.PdfObject) (iso32005Ref, bool) {
	if entry == nil {
		return iso32005Ref{}, false
	}
	if arr, err := document.ResolveArray(ctx, state.doc, entry); err == nil && len(arr) >= 2 {
		name, nerr := document.ResolveName(ctx, state.doc, arr[0])
		ns, derr := document.ResolveDict(ctx, state.doc, arr[1])
		if nerr != nil || name == "" || derr != nil || ns == nil {
			return iso32005Ref{}, false
		}
		out := iso32005Ref{name: name, ns: ns}
		if r, isRef := arr[1].(ast.PdfIndirectRef); isRef {
			out.nsNum = r.ObjectNum
		}
		if uri, uerr := document.ResolveString(ctx, state.doc, ns["NS"]); uerr == nil {
			out.uri = string(uri)
		}
		return out, true
	}
	name, err := document.ResolveName(ctx, state.doc, entry)
	if err != nil || name == "" {
		return iso32005Ref{}, false
	}
	return iso32005Ref{name: name}, true
}

// iso32005StandardKey maps a standard structure type to its Table 5 key,
// collapsing numbered headings onto "Hn" (ISO 32000-2 §14.8.4.6.2).
// Returns "" for a non-standard type.
//
// A type is standard only within the namespace that defines it
// (ISO 32000-2:2020, 14.8.6), so the namespace the reference carries selects
// the vocabulary: TOC keys as TOC in the PDF 1.7 namespace and as nothing in
// the PDF 2.0 one. Table 5 covers the two PDF standard structure namespaces
// alone, so a MathML type keys as nothing even though 14.8.6 makes it standard.
func iso32005StandardKey(ref iso32005Ref) string {
	if ref.uri == mathMLNamespaceURI || !isStandardStructTypeInNS(ref.name, ref.uri) {
		return ""
	}
	if iso32005HnRe.MatchString(string(ref.name)) {
		return "Hn"
	}
	return string(ref.name)
}

// iso32005Kids resolves an element's /K children into Table 5 keys and reports
// whether any content items are present: marked-content MCID integers, MCR
// dictionaries, and OBJR object references all count. An OBJR is a reference to
// a content-bearing object, so it is itself a content item: a Document whose
// only kid is an OBJR contains content directly and fails Table 5's
// Document-content rule. Each kid resolves in its own namespace, so the kid
// dictionary drives the lookup rather than the type name alone.
//
// A kid whose own key is in [iso32005PassThroughTypes] contributes its kids and
// its content items instead of itself, recursively: Table 5 attributes what a
// Part, Div, or NonStruct wraps to the enclosing element.
//
// # Corpus evidence
//
//   - verapdf PDF_UA-1__7.18.4-t01-fail-a: a Document whose only kid is an
//     OBJR, the golden shape of the Document-content rule.
func iso32005Kids(ctx context.Context, state *walkState, elem ast.PdfDict) (kidKeys []string, hasContent bool) {
	kidKeys, hasContent, _ = iso32005KidsWithin(ctx, state, elem, nil)
	return kidKeys, hasContent
}

// iso32005KidsWithin is [iso32005Kids] for a check that judges the wrappers
// themselves, bounded by steps ([lookThrough]). whole is false when it did not
// read every kid.
func iso32005KidsWithin(ctx context.Context, state *walkState, elem ast.PdfDict, steps *deepSteps) (kidKeys []string, hasContent, whole bool) {
	whole = lookThrough(ctx, state.doc, elem, steps, func(item ast.PdfObject) ast.PdfDict {
		switch v := item.(type) {
		case ast.PdfInt:
			hasContent = true
		case ast.PdfDict:
			switch typeName, _ := document.ResolveName(ctx, state.doc, v["Type"]); typeName {
			case "MCR", "OBJR":
				hasContent = true
				return nil
			}
			s, serr := document.ResolveName(ctx, state.doc, v["S"])
			if serr != nil || s == "" {
				return nil
			}
			switch key := iso32005Key(ctx, state, v, s); {
			case iso32005PassThroughTypes[key]:
				return v
			case key != "":
				kidKeys = append(kidKeys, key)
			}
		}
		return nil
	})
	return kidKeys, hasContent, whole
}

// validateISO32005 evaluates the Table 5 entries for one element of the
// PDF/UA-2 structure walk. typeName is the element's structure type as
// written; parentKey is the parent's already-resolved Table 5 key, or the
// "StructTreeRoot" sentinel for a root child. Role-mapped or namespaced
// types that do not resolve to a standard type are skipped, never guessed.
func validateISO32005(ctx context.Context, state *walkState, elem ast.PdfDict, typeName ast.PdfName, parentKey string) {
	iso32005Once.Do(iso32005BuildIndexes)

	selfKey := iso32005Key(ctx, state, elem, typeName)
	if selfKey == "" {
		return
	}

	if parentKey != "" {
		if rule, forbidden := iso32005ForbiddenParents[selfKey][parentKey]; forbidden {
			state.results.addf(rule, "%s inside %s", typeName, parentKey)
		}
	}

	constraints := iso32005ParentRules[selfKey]
	if len(constraints) == 0 {
		return
	}
	kidKeys, hasContent := iso32005Kids(ctx, state, elem)
	counts := make(map[string]int, len(kidKeys))
	for _, k := range kidKeys {
		counts[k]++
	}
	grouping := iso32005IsGrouping(selfKey, hasContent, kidKeys)

	for _, e := range constraints {
		violated := false
		switch e.Kind {
		case "noContent":
			violated = hasContent
		case "kidMaxOne":
			violated = counts[e.Child] > 1
		case "kidZeroUnlessGrouping":
			violated = !grouping && counts[e.Child] > 0
		case "kidMaxOneIfGrouping":
			violated = grouping && counts[e.Child] > 1
		case "kidZeroUnlessGroupingHn":
			violated = !grouping && counts["Hn"] > 0
		case "kidExactlyOne":
			// Evaluated at the structure tree root by
			// [validateISO32005Root]; the root has no walkElement visit.
		}
		if !violated {
			continue
		}
		if e.Kind == "noContent" {
			state.results.addf(e.Rule, "%s violates Table 5 inclusion for %s: %s", typeName, e.Child, iso32005ContentCarrier(ctx, state, elem))
			continue
		}
		state.results.addf(e.Rule, "%s violates Table 5 inclusion for %s", typeName, e.Child)
	}
}

// iso32005ContentCarrier names where the content items [iso32005Kids] found
// for elem come from: elem's own /K, or the first pass-through kid whose
// subtree holds them. ISO/TS 32005 Table 5 (ISO 32000-2:2020, Annex L) looks
// through Div, Part and NonStruct, so a Document fails "Document-content" for
// an MCID its Div holds, and the finding has to name the Div for a reader to
// find the content.
//
// # Corpus evidence
//
//   - litho/pdf complex_2a: remediated at PDF/UA-2, its Div (object 19) holds
//     MCID 1 directly, a painted rectangle, once remediation drops the
//     /Div -> /Custom entry that kept it non-standard. Moving that MCID under
//     a P inside the Div clears the rule on veraPDF 1.30.2, so the Div is the
//     one carrier. The element to give it (a P, a Figure needing /Alt, an
//     artifact) is a reading of the content, so remediation leaves it to this
//     finding.
//   - litho/pdf typedreads_1b: its Document lists a marked-content reference
//     itself.
func iso32005ContentCarrier(ctx context.Context, state *walkState, elem ast.PdfDict) string {
	items, err := document.ResolveArray(ctx, state.doc, elem["K"])
	if err != nil {
		items = ast.PdfArray{elem["K"]}
	}
	var via []string
	for _, item := range items {
		resolved, rerr := document.ResolveObject(ctx, state.doc, item)
		if rerr != nil || resolved == nil {
			continue
		}
		v, isDict := resolved.(ast.PdfDict)
		if !isDict {
			if _, isMCID := resolved.(ast.PdfInt); isMCID {
				return "it holds a content item itself"
			}
			continue
		}
		if t, _ := document.ResolveName(ctx, state.doc, v["Type"]); t == "MCR" || t == "OBJR" {
			return "it holds a content item itself"
		}
		s, serr := document.ResolveName(ctx, state.doc, v["S"])
		if serr != nil || s == "" || !iso32005PassThroughTypes[iso32005Key(ctx, state, v, s)] {
			continue
		}
		if _, has := iso32005Kids(ctx, state, v); !has {
			continue
		}
		name := string(s)
		if ref, ok := item.(ast.PdfIndirectRef); ok {
			name = fmt.Sprintf("%s (object %d)", s, ref.ObjectNum)
		}
		via = append(via, name)
	}
	if len(via) == 0 {
		return "a kid it looks through holds a content item"
	}
	return "content items held by its " + strings.Join(via, ", ") + ", which Table 5 looks through"
}

// validateISO32005Root evaluates the StructTreeRoot-scoped Table 5
// entries (kidExactlyOne: the root shall contain exactly one Document).
func validateISO32005Root(ctx context.Context, state *walkState, structTreeRoot ast.PdfDict) {
	iso32005Once.Do(iso32005BuildIndexes)
	kidKeys, _ := iso32005Kids(ctx, state, structTreeRoot)
	counts := make(map[string]int, len(kidKeys))
	for _, k := range kidKeys {
		counts[k]++
	}
	for _, e := range iso32005ParentRules["StructTreeRoot"] {
		if e.Kind == "kidExactlyOne" && counts[e.Child] != 1 {
			state.results.addf(e.Rule, "StructTreeRoot contains %d %s elements, want exactly 1", counts[e.Child], e.Child)
		}
	}
}

// iso32005Interposers lists, in preference order, the containers
// [ISO32005Interposer] may put between a parent and a child the ISO/TS 32005
// Table 5 matrix will not let touch. They are ordered from the most generic
// block container to the most specific, so a repair reaches for P before it
// reaches for a list or a section, and none of them is a pass-through type
// (Table 5 looks through Div, Part and NonStruct, which would re-attribute the
// child to the original parent and repair nothing).
var iso32005Interposers = []string{"P", "Sect", "L", "Art", "Figure", "Table"}

// ISO32005Interposer returns a structure type that may legally sit between
// parent and child, for a pairing Table 5 forbids directly. It reports false
// when the pairing is already legal, or when no candidate can hold the child.
//
// Remediation needs this because moving an element under a new parent can
// create a containment fault the input never had: wrapping a document's
// top-level elements in a Document turns a stray LI into "Table 5.
// Document-LI". The answer is read out of the same matrix the validator
// applies, so the two cannot drift, rather than hardcoded per type.
func ISO32005Interposer(parent, child string) (string, bool) {
	iso32005Once.Do(iso32005BuildIndexes)
	if _, forbidden := iso32005ForbiddenParents[child][parent]; !forbidden {
		return "", false
	}
	for _, candidate := range iso32005Interposers {
		if _, bad := iso32005ForbiddenParents[candidate][parent]; bad {
			continue
		}
		if _, bad := iso32005ForbiddenParents[child][candidate]; bad {
			continue
		}
		return candidate, true
	}
	return "", false
}
