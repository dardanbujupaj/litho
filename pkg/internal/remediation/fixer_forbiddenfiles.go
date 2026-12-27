package remediation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/mutations"
)

// matchForbiddenFiles matches the rules that forbid an attached file: ISO
// 19005-1, 6.1.11 t1 and t2, which permit none, and ISO 19005-2, 6.8 t5 and
// ISO 19005-4, 6.9 t3, which permit only one that is a conforming PDF/A
// document itself. No rule of ISO 19005-3 forbids one, and none of ISO
// 19005-4 does at conformance levels E and F.
//
// Each is matched on the whole specification, clause and test, never on the
// clause alone: a clause number means another requirement in another part. ISO
// 19005-4, 6.1.11 is about permissions, and ISO 19005-2, 6.9 t3 is an
// optional-content rule sharing the clause and the test number of ISO 19005-4,
// 6.9 t3.
func matchForbiddenFiles(v compliance.Violation) bool {
	switch v.Rule.Specification {
	case "ISO_19005_1":
		return v.Rule.Clause == "6.1.11" && (v.Rule.TestNumber == 1 || v.Rule.TestNumber == 2)
	case "ISO_19005_2":
		return v.Rule.Clause == "6.8" && v.Rule.TestNumber == 5
	case "ISO_19005_4":
		return v.Rule.Clause == "6.9" && v.Rule.TestNumber == 3
	default:
		return false
	}
}

// forbiddenFileMarkers end the file specification's label in every context the
// checks behind [matchForbiddenFiles] write: "object 6: embedded file is not a
// PDF document", "object 5 /AF[0]: file specification contains EF key".
var forbiddenFileMarkers = []string{": embedded file ", ": file specification contains EF key"}

// fileSpecAt names a file specification: its object number and an empty path
// for an indirect one, the number of the object holding it and its path there
// for one written inline. The path is spelled as [rewriteInlineFileSpecs]
// spells it.
type fileSpecAt struct {
	object int
	path   string
}

// String names the place in a report line.
func (at fileSpecAt) String() string {
	if at.path == "" {
		return fmt.Sprintf("object %d", at.object)
	}
	return fmt.Sprintf("object %d %s", at.object, at.path)
}

// parseFileSpecContext reads which file specification a violation context
// names, and false for any context [forbiddenFileMarkers] does not end and for
// object 0, which addresses nothing: an unreadable context removes nothing
// rather than writing to a guessed object.
func parseFileSpecContext(s string) (fileSpecAt, bool) {
	const prefix = "object "
	end := -1
	for _, marker := range forbiddenFileMarkers {
		end = max(end, strings.LastIndex(s, marker))
	}
	if !strings.HasPrefix(s, prefix) || end < len(prefix) {
		return fileSpecAt{}, false
	}
	num, path, _ := strings.Cut(s[len(prefix):end], " ")
	objNum, err := intconv.Atoi(num)
	if err != nil || objNum <= 0 {
		return fileSpecAt{}, false
	}
	return fileSpecAt{object: objNum, path: path}, true
}

// forbiddenFilesReads is what [fixForbiddenFiles] reads of a violation beyond
// its rule: the file specification it names ([parseFileSpecContext]).
func forbiddenFilesReads(v compliance.Violation) string {
	at, ok := parseFileSpecContext(v.Context)
	if !ok {
		return ""
	}
	return strconv.Itoa(at.object) + " " + at.path
}

// fixForbiddenFiles removes every attached file the profile forbids, in every
// mode, and names each one with its size and the rule in the report. A file has
// no other conforming form: litho cannot turn a spreadsheet, or a PDF that is
// not PDF/A, into the PDF/A document ISO 19005-2 and ISO 19005-4 ask for, and
// ISO 19005-1 permits no file at all.
//
// The rules name file specifications, and only a named one loses its file: a
// PDF/A file stays in a PDF/A-2 or PDF/A-4 document, and PDF/A-3, which Factur-X
// stands on, never reaches this fixer (see [matchForbiddenFiles]). It loses
// /EF and /RF, the keys that embed files (ISO 32000-1, 7.11.3, Table 44), and
// everything that presents the file goes with it:
//
//   - Its entry in the /EmbeddedFiles name tree, and the tree once it is empty.
//   - Its entry in an /AF array, wherever the array is.
//   - The FileAttachment annotation holding it, with its pop-up, its replies
//     and its structure element. Its icon would open nothing, and /FS is
//     required (12.5.6.15, Table 184).
//   - The portfolio view, /Collection, once no attached file is left, and
//     before that the name of the file it opens first.
//
// The specification stays for whatever else names it, such as a link to the
// external file. A Screen or RichMedia annotation goes in the annotations fixer
// where the profile forbids it.
//
// It is a resource fixer: a rollback of the content tier, which protects what
// the pages show, brings no forbidden file back.
//
// # Corpus evidence
//
//   - All corpora: a PDF/A-1b file specification carries /EF with no
//     /EmbeddedFiles tree in 18 of the cells, so the tree alone is no answer.
//   - pdfjs issue14203.pdf: a FileAttachment's inline /FS embeds a TeX file.
//   - litho/pdf inlinefs_4.pdf: two inline /AF entries embed a file.
func fixForbiddenFiles(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ Options, violations []compliance.Violation, _ string) ([]string, error) {
	catalogRef, ok := catalogRefForFixer(ctx, doc)
	if !ok {
		return nil, nil
	}
	r := &fileRemoval{
		alloc:      alloc,
		doc:        doc,
		catalogRef: catalogRef,
		rules:      make(map[fileSpecAt]string),
		gone:       make(map[int]bool),
		reported:   make(map[string]bool),
		sizes:      make(map[int]string),
		sizeBudget: doc.Limits().MaxEmbeddedFileBytes,
	}
	for _, v := range violations {
		if at, ok := parseFileSpecContext(v.Context); ok {
			if _, named := r.rules[at]; !named {
				r.rules[at] = ruleLine(v)
			}
		} else if v.Rule.Specification == "ISO_19005_1" && v.Rule.TestNumber == 2 {
			r.treeRule = ruleLine(v)
		}
	}
	if len(r.rules) == 0 && r.treeRule == "" {
		return nil, nil
	}

	// Which annotations hold their specification inline is read before the
	// specifications are emptied, and which of those were emptied after.
	inlineHolders := r.inlineFileHolders(ctx)
	if err := r.stripNamedSpecs(ctx); err != nil {
		return nil, err
	}
	r.pruneCatalog(ctx)
	if err := r.pruneAssociatedFiles(ctx); err != nil {
		return nil, err
	}
	if err := r.removeAnnotations(ctx, inlineHolders); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("removing forbidden attached files: %w", err)
	}
	return r.fixes, nil
}

// ruleLine states the rule v fails, as the validator words it.
func ruleLine(v compliance.Violation) string {
	s := v.Structured()
	standard := strings.Replace(strings.Replace(s.Specification, "_", " ", 1), "_", "-", 1)
	return fmt.Sprintf("%s, %s t%d: %s", standard, s.Clause, s.TestNumber, s.Message)
}

// fileRemoval carries one [fixForbiddenFiles] run.
type fileRemoval struct {
	alloc      *writer.ObjAllocator
	doc        *document.Document
	catalogRef ast.PdfIndirectRef
	// rules holds the file specifications to empty, each with the rule that
	// forbids its file, and treeRule the one that forbids the name tree
	// itself, "" where the profile permits it.
	rules    map[fileSpecAt]string
	treeRule string
	// gone holds the object numbers of the emptied specifications.
	gone map[int]bool
	// reported holds the files the report names, so one that several
	// specifications embed is named once.
	reported map[string]bool
	// sizes caches the stated size of each embedded file stream by object
	// number, and sizeBudget is how many decoded bytes are left to count.
	sizes      map[int]string
	sizeBudget int64
	fixes      []string
}

// stripNamedSpecs takes the file out of every named file specification.
func (r *fileRemoval) stripNamedSpecs(ctx context.Context) error {
	places := slices.SortedFunc(maps.Keys(r.rules), func(a, b fileSpecAt) int {
		if a.object != b.object {
			return a.object - b.object
		}
		return strings.Compare(a.path, b.path)
	})
	inline := false
	for _, at := range places {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("removing forbidden attached files: %w", err)
		}
		if at.path != "" {
			inline = true
			continue
		}
		r.stripSpecObject(ctx, at.object, r.rules[at])
	}
	if !inline {
		return nil
	}
	return rewriteInlineFileSpecs(ctx, r.alloc, r.doc, func(container int, path string, spec ast.PdfDict) (ast.PdfObject, bool) {
		at := fileSpecAt{object: container, path: path}
		rule, named := r.rules[at]
		if _, embeds := spec["EF"]; !named || !embeds {
			return nil, false
		}
		r.report(ctx, spec, at.String(), rule)
		if strings.HasSuffix(path, "]") {
			// An array entry has no other user: null is what the pruning
			// of the array drops.
			return ast.PdfNull{}, true
		}
		return withoutFile(spec), true
	})
}

// stripSpecObject takes the file out of the file specification at objNum.
func (r *fileRemoval) stripSpecObject(ctx context.Context, objNum int, rule string) {
	spec := resolveFromAllocOrDoc(ctx, r.alloc, r.doc, ast.PdfIndirectRef{ObjectNum: objNum})
	if _, embeds := spec["EF"]; !embeds {
		return
	}
	r.report(ctx, spec, fileSpecAt{object: objNum}.String(), rule)
	r.gone[objNum] = true
	r.alloc.AllocAt(objNum, withoutFile(spec))
}

// withoutFile returns a copy of the file specification spec that embeds no
// file: /EF holds the files and /RF their related ones (ISO 32000-1, 7.11.3,
// Table 44).
func withoutFile(spec ast.PdfDict) ast.PdfDict {
	stripped := maps.Clone(spec)
	delete(stripped, "EF")
	delete(stripped, "RF")
	return stripped
}

// report names the file spec embeds, once for each name and stream.
func (r *fileRemoval) report(ctx context.Context, spec ast.PdfDict, place, rule string) {
	name := "without a name"
	for _, key := range []ast.PdfName{"UF", "F"} {
		if s, err := document.ResolveString(ctx, r.doc, spec[key]); err == nil && s != "" {
			name = strconv.Quote(document.DecodePdfString(s))
			break
		}
	}
	// Best-effort: a specification whose /EF does not resolve is reported
	// with its size unknown.
	ef, _ := document.ResolveDict(ctx, r.doc, spec["EF"])
	streamObj := ef["F"]
	if streamObj == nil {
		streamObj = ef["UF"]
	}
	if ref, ok := streamObj.(ast.PdfIndirectRef); ok {
		key := strconv.Itoa(ref.ObjectNum) + " " + name
		if r.reported[key] {
			return
		}
		r.reported[key] = true
	}
	r.fixes = append(r.fixes, fmt.Sprintf("removed attached file %s (%s, %s): %s", name, place, r.fileSize(ctx, streamObj), rule))
}

// fileSize states the decoded size of the embedded file stream obj. It counts
// the bytes rather than read /Params /Size, which is optional and unchecked.
//
// The files of one run share the budget [models.Limits.MaxEmbeddedFileBytes]
// sets for one, an anti-DoS guard: a crafted document can name any number of
// streams that decode to gigabytes, and the size only informs the reader. A
// file past what is left is stated as larger than that, without being read
// further.
func (r *fileRemoval) fileSize(ctx context.Context, obj ast.PdfObject) string {
	const unknown = "size unknown"
	var stream ast.PdfStream
	ref, isRef := obj.(ast.PdfIndirectRef)
	if isRef {
		if known, ok := r.sizes[ref.ObjectNum]; ok {
			return known
		}
		s, ok := liveStream(ctx, r.alloc, r.doc, ref)
		if !ok {
			return unknown
		}
		stream = s
	} else {
		s, err := document.ResolveStream(ctx, r.doc, obj)
		if err != nil || s.Dict == nil {
			return unknown
		}
		stream = s
	}

	size := unknown
	n, err := r.countBytes(ctx, stream)
	switch {
	case n > r.sizeBudget:
		size = fmt.Sprintf("more than %d bytes", r.sizeBudget)
		n = r.sizeBudget
	case err == nil:
		size = fmt.Sprintf("%d bytes", n)
	default:
		r.doc.Logger.Debug("remediation: reading the size of an attached file", slog.Any("err", err))
	}
	r.sizeBudget -= n
	if isRef {
		r.sizes[ref.ObjectNum] = size
	}
	return size
}

// countBytes decodes stream and counts its bytes, up to one past the budget.
func (r *fileRemoval) countBytes(ctx context.Context, stream ast.PdfStream) (n int64, err error) {
	rc, err := r.doc.NewStreamReader(ctx, stream)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, rc.Close()) }()
	return io.Copy(io.Discard, io.LimitReader(rc, r.sizeBudget+1))
}

// pruneCatalog takes the removed files out of the catalog's /Names
// /EmbeddedFiles tree and /Collection. The name dictionary is written where it
// is: at its own object number, or inline in the catalog.
func (r *fileRemoval) pruneCatalog(ctx context.Context) {
	catalog := resolveFromAllocOrDoc(ctx, r.alloc, r.doc, r.catalogRef)
	names := liveDictValue(ctx, r.alloc, r.doc, catalog["Names"])
	tree, has := names["EmbeddedFiles"]
	if !has {
		return
	}
	var entries []mutations.EFEntry
	truncated := mutations.CollectEmbeddedFileEntries(ctx, r.alloc, r.doc, tree, 0, &entries)

	var kept []mutations.EFEntry
	if r.treeRule != "" {
		// The tree goes whole, and takes with it what no rule named: a
		// value the validator does not read as a file specification.
		for _, e := range entries {
			r.dropTreeEntry(ctx, e)
		}
	} else {
		kept = slices.DeleteFunc(slices.Clone(entries), func(e mutations.EFEntry) bool { return r.names(e.Ref) })
		// A tree nested past the walk's bound would lose the entries the
		// walk did not reach. It keeps the emptied specifications instead,
		// which no rule judges.
		if truncated || len(kept) == len(entries) {
			return
		}
	}

	newNames := maps.Clone(names)
	if len(kept) == 0 {
		delete(newNames, "EmbeddedFiles")
	} else {
		root := ast.PdfDict{"Names": mutations.EmbeddedFilesArray(kept)}
		if ref, ok := tree.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
			r.alloc.AllocAt(ref.ObjectNum, root)
		} else {
			newNames["EmbeddedFiles"] = root
		}
	}
	newCatalog := maps.Clone(catalog)
	if ref, ok := catalog["Names"].(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
		r.alloc.AllocAt(ref.ObjectNum, newNames)
	} else {
		newCatalog["Names"] = newNames
	}
	if len(kept) == 0 {
		r.fixes = append(r.fixes, "removed /EmbeddedFiles from catalog /Names")
	}
	r.pruneCollection(ctx, newCatalog, kept)
	r.alloc.AllocAt(r.catalogRef.ObjectNum, newCatalog)
}

// dropTreeEntry reports the file of a name tree entry that still embeds one
// when the whole tree goes, and empties its specification when it is an
// object.
func (r *fileRemoval) dropTreeEntry(ctx context.Context, e mutations.EFEntry) {
	if ref, ok := e.Ref.(ast.PdfIndirectRef); ok {
		r.stripSpecObject(ctx, ref.ObjectNum, r.treeRule)
		return
	}
	if spec, ok := e.Ref.(ast.PdfDict); ok && spec["EF"] != nil {
		r.report(ctx, spec, "/EmbeddedFiles", r.treeRule)
	}
}

// pruneCollection takes the portfolio view out of catalog once no attached file
// is left to list (ISO 32000-1, 12.3.5), and until then /D, the file it opens
// first, when that one is not in kept: absent, a reader opens the document
// itself (Table 155).
func (r *fileRemoval) pruneCollection(ctx context.Context, catalog ast.PdfDict, kept []mutations.EFEntry) {
	obj, has := catalog["Collection"]
	if !has {
		return
	}
	if len(kept) == 0 {
		delete(catalog, "Collection")
		r.fixes = append(r.fixes, "removed /Collection from catalog, left with no attached file")
		return
	}
	collection := liveDictValue(ctx, r.alloc, r.doc, obj)
	first, err := document.ResolveString(ctx, r.doc, collection["D"])
	if err != nil || first == "" {
		return
	}
	name := document.DecodePdfString(first)
	if slices.ContainsFunc(kept, func(e mutations.EFEntry) bool { return e.Name == name }) {
		return
	}
	newCollection := maps.Clone(collection)
	delete(newCollection, "D")
	if ref, ok := obj.(ast.PdfIndirectRef); ok && ref.ObjectNum > 0 {
		r.alloc.AllocAt(ref.ObjectNum, newCollection)
		return
	}
	catalog["Collection"] = newCollection
}

// names reports whether obj, an entry of an array of file specifications, is
// one the run emptied: a reference to it, or the null an inline one became.
func (r *fileRemoval) names(obj ast.PdfObject) bool {
	switch v := obj.(type) {
	case ast.PdfIndirectRef:
		return r.gone[v.ObjectNum]
	case ast.PdfNull:
		return true
	}
	return false
}

// pruneAssociatedFiles takes the removed files out of every /AF array: ISO
// 32000-2, 14.13 puts one on the catalog, a page, an annotation, an XObject, a
// structure element or a marked-content property list. An array left empty
// takes its key with it. Only an entry naming an emptied specification goes, so
// a resource that happens to be called /AF is left alone.
func (r *fileRemoval) pruneAssociatedFiles(ctx context.Context) error {
	_, err := walkNumberedObjects(ctx, r.alloc, r.doc,
		func(_ int, d ast.PdfDict) (ast.PdfDict, bool) {
			pruned, changed := r.withoutAssociations(ctx, d, 0)
			nd, ok := pruned.(ast.PdfDict)
			return nd, changed && ok
		},
		func(_ int, a ast.PdfArray) (ast.PdfArray, bool) {
			pruned, changed := r.withoutAssociations(ctx, a, 0)
			na, ok := pruned.(ast.PdfArray)
			return na, changed && ok
		})
	if err != nil {
		return fmt.Errorf("removing associated files: %w", err)
	}
	return nil
}

// withoutAssociations returns obj, a direct value at depth below the top of an
// object, with the /AF arrays in it pruned, and whether one was.
func (r *fileRemoval) withoutAssociations(ctx context.Context, obj ast.PdfObject, depth int) (ast.PdfObject, bool) {
	if depth > maxInlineFileSpecDepth || ctx.Err() != nil {
		return obj, false
	}
	switch v := obj.(type) {
	case ast.PdfArray:
		var rebuilt ast.PdfArray
		for i, item := range v {
			if pruned, changed := r.withoutAssociations(ctx, item, depth+1); changed {
				if rebuilt == nil {
					rebuilt = slices.Clone(v)
				}
				rebuilt[i] = pruned
			}
		}
		if rebuilt != nil {
			return rebuilt, true
		}
	case ast.PdfDict:
		var rebuilt ast.PdfDict
		for key, value := range v {
			pruned, changed := value, false
			if key == "AF" {
				pruned, changed = r.prunedAF(ctx, value)
			}
			if !changed {
				pruned, changed = r.withoutAssociations(ctx, value, depth+1)
			}
			if !changed {
				continue
			}
			if rebuilt == nil {
				rebuilt = maps.Clone(v)
			}
			if pruned == nil {
				delete(rebuilt, key)
			} else {
				rebuilt[key] = pruned
			}
		}
		if rebuilt != nil {
			return rebuilt, true
		}
	}
	return obj, false
}

// prunedAF returns the value of an /AF entry without the removed files, nil
// when none is left, and whether one was there. An array that is an object of
// its own is written inline, so one several dictionaries share needs no
// rewrite. A single file specification is read where an array is expected, as
// attachment extraction reads it.
func (r *fileRemoval) prunedAF(ctx context.Context, value ast.PdfObject) (ast.PdfObject, bool) {
	if r.names(value) {
		return nil, true
	}
	arr := liveArray(ctx, r.alloc, r.doc, value)
	kept := slices.DeleteFunc(slices.Clone(arr), r.names)
	if len(kept) == len(arr) {
		return value, false
	}
	if len(kept) == 0 {
		return nil, true
	}
	return kept, true
}

// annotSheets reads the /Annots of every page.
func (r *fileRemoval) annotSheets(ctx context.Context) []annotSheet {
	catalog := resolveFromAllocOrDoc(ctx, r.alloc, r.doc, r.catalogRef)
	var pages []annotPageEntry
	collectPageRefs(ctx, r.alloc, r.doc, catalog["Pages"], &pages, make(map[int]bool))
	return readAnnotSheets(ctx, r.alloc, r.doc, pages)
}

// inlineFileHolders returns the FileAttachment annotations whose /FS is written
// inline and embeds a file.
func (r *fileRemoval) inlineFileHolders(ctx context.Context) map[annotSlot]bool {
	holders := make(map[annotSlot]bool)
	for si, sh := range r.annotSheets(ctx) {
		for i, dict := range sh.dicts {
			if spec, inline := dict["FS"].(ast.PdfDict); inline && sh.subtypes[i] == "FileAttachment" && spec["EF"] != nil {
				holders[annotSlot{si, i}] = true
			}
		}
	}
	return holders
}

// removeAnnotations removes the FileAttachment annotations whose file is gone,
// and what goes with them ([planRemovals]). inlineHolders are those that held
// an inline specification with a file before the files went.
func (r *fileRemoval) removeAnnotations(ctx context.Context, inlineHolders map[annotSlot]bool) error {
	sheets := r.annotSheets(ctx)
	plan := planRemovals(ctx, r.doc, sheets, func(at annotSlot) (string, bool) {
		sh := sheets[at.sheet]
		if sh.subtypes[at.entry] != "FileAttachment" {
			return "", false
		}
		gone := false
		switch spec := sh.dicts[at.entry]["FS"].(type) {
		case ast.PdfIndirectRef:
			gone = r.gone[spec.ObjectNum]
		case ast.PdfDict:
			gone = inlineHolders[at] && spec["EF"] == nil
		}
		return "removed FileAttachment annotation of a removed file", gone
	})

	var removed []mutations.RemovedAnnotation
	for si := range sheets {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("removing the annotations of removed files: %w", err)
		}
		sh := &sheets[si]
		kept := make(ast.PdfArray, 0, len(sh.annots))
		for i, obj := range sh.annots {
			reason, gone := plan.reason(si, i, obj)
			if !gone {
				kept = append(kept, obj)
				continue
			}
			r.fixes = append(r.fixes, fmt.Sprintf("%s from page %d", reason, sh.number))
			removed = append(removed, mutations.RemovedAnnotation{Obj: obj, Dict: sh.dicts[i]})
		}
		if len(kept) < len(sh.annots) {
			writeSheetAnnots(ctx, r.alloc, r.doc, sh, kept)
		}
	}
	if err := mutations.UntagRemovedAnnotations(ctx, r.alloc, r.doc, r.catalogRef, removed); err != nil {
		return fmt.Errorf("removing the annotations of removed files: %w", err)
	}
	// Null the annotation objects as well, as [fixAnnotFlags] does: an
	// incremental update keeps an object no array names any more, and the
	// rules that sweep every object still judge it.
	for _, a := range removed {
		if ref, isRef := a.Obj.(ast.PdfIndirectRef); isRef && ref.ObjectNum > 0 {
			r.alloc.AllocAt(ref.ObjectNum, ast.PdfNull{})
		}
	}
	return nil
}
