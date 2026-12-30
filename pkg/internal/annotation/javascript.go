package annotation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// ExtractDocumentScripts extracts document-level JavaScript scripts from the PDF Name tree.
func ExtractDocumentScripts(ctx context.Context, doc *document.Document) ([]string, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("getting catalog for document scripts: %w", err)
	}

	namesObj, ok := catalog.Dict["Names"]
	if !ok {
		return nil, nil // No names dictionary
	}

	namesDict, err := document.ResolveDict(ctx, doc, namesObj)
	if err != nil {
		return nil, fmt.Errorf("resolving Names dict: %w", err)
	}
	if namesDict == nil {
		return nil, fmt.Errorf("/Names is not a dictionary")
	}

	jsObj, ok := namesDict["JavaScript"]
	if !ok {
		return nil, nil // No document-level JS
	}

	var scripts []string
	err = extractJSTree(ctx, doc, jsObj, &scripts)
	if err != nil {
		return nil, fmt.Errorf("extracting document scripts: %w", err)
	}

	return scripts, nil
}

// javaScriptEntry returns the /JS entry of action when action is a
// JavaScript action (ISO 32000-1, 12.6.4.16, Table 217), unresolved, and
// whether it is one that holds the entry.
func javaScriptEntry(ctx context.Context, doc *document.Document, action ast.PdfDict) (ast.PdfObject, bool) {
	if s, err := document.ResolveName(ctx, doc, action["S"]); err != nil || s != "JavaScript" {
		return nil, false
	}
	js, ok := action["JS"]
	return js, ok
}

// actionScript returns the script js holds, js being the /JS entry of a
// JavaScript action, and whether it holds one. Every reader of a script calls
// it, so a script reads the same wherever the document stores it.
//
// ISO 32000-1, 12.6.4.16, Table 217 makes the entry "a text string or text
// stream", and 7.9.3 encodes a text stream's bytes by the rules of a text
// string (7.9.2.2): UTF-16BE with its byte order mark, UTF-8 with its mark
// from PDF 2.0, else PDFDocEncoding. Both forms decode through
// [document.DecodePdfString], the stream once its filters are undone. A
// stream whose filters fail, and any other object, hold no script.
//
// # Corpus evidence
//
//   - pdfjs, pdfcpu, govdocs, verapdf, litho/pdf: of 2,702 /JS entries, 358
//     are streams; 54 of those hold a byte outside ASCII, 37 as UTF-16BE with
//     its mark and 17 in PDFDocEncoding, and none as UTF-8.
//   - pdfjs bug1899804.pdf: the calculate script of 2060.Barcode is a
//     PDFDocEncoding stream naming the field "2060.Straße"; read as raw bytes
//     it failed to parse.
//   - pdfjs issue13132.pdf: the calculate scripts of 205_61 and 205_76 are
//     PDFDocEncoding streams with a pound sign in an alert text; read as raw
//     bytes they failed to parse.
//   - pdfjs issue17906.pdf: 31 of its 32 document-level scripts are UTF-16BE
//     streams.
func actionScript(ctx context.Context, doc *document.Document, js ast.PdfObject) (string, bool) {
	res, err := document.ResolveObject(ctx, doc, js)
	if err != nil {
		return "", false
	}
	switch v := res.(type) {
	case ast.PdfString:
		return document.DecodePdfString(v), true
	case ast.PdfStream:
		data, err := doc.DecodeStream(ctx, v)
		if err != nil {
			return "", false
		}
		return document.DecodePdfString(ast.PdfString(data)), true
	}
	return "", false
}

// maxDocumentScriptsSize bounds the total script text collected from the name
// tree, counted as decoded. Anti-DoS guard, not spec-mandated.
//
// The visited set bounds how many NODES are walked, and says nothing about the
// bytes each node contributes: every /JS entry may be a stream decoding under
// its own decompression cap, so without this the total grows with the number of
// entries a file names rather than with anything a document could legitimately
// script. Measured on a leaf of 20 compressed streams, 328 KB of input
// collected 160 MB.
//
// 4 MB is chosen against real documents rather than by round number, and
// leaves better than 60x headroom over the heaviest one.
//
// # Corpus evidence
//
//   - All corpora: of 59 files naming /JavaScript, 30 carry document-level
//     scripts.
//   - pdfjs issue20914.pdf: carries the largest total, 60,881 bytes across 65
//     scripts.
const maxDocumentScriptsSize = 4 << 20

// addScript records one script and enforces maxDocumentScriptsSize across the
// whole walk. total is kept by the caller of the walk rather than recomputed
// per node so the bound is on the sum, which is the quantity a crafted file
// controls.
func addScript(scripts *[]string, total *int, s string) error {
	*scripts = append(*scripts, s)
	*total += len(s)
	if *total > maxDocumentScriptsSize {
		return fmt.Errorf("document JavaScript exceeds %d MB limit", maxDocumentScriptsSize>>20)
	}
	return nil
}

// extractJSTree collects the scripts of the name tree rooted at root (ISO
// 32000-1, 7.7.4, Table 31), each node and each /Kids array read once
// ([document.VisitedBefore]).
func extractJSTree(ctx context.Context, doc *document.Document, root ast.PdfObject, scripts *[]string) error {
	total := 0
	visited := make(map[int]bool)
	return document.Descend(ctx, ast.PdfArray{root}, struct{}{}, func(node ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if document.VisitedBefore(node, visited) {
			return nil, down, nil
		}
		nodeDict, err := document.ResolveDict(ctx, doc, node)
		if err != nil {
			return nil, down, fmt.Errorf("resolving JS name tree node: %w", err)
		}
		if nodeDict == nil {
			return nil, down, nil
		}
		if kidsObj, ok := nodeDict["Kids"]; ok {
			if document.VisitedBefore(kidsObj, visited) {
				return nil, down, nil
			}
			kids, err := document.ResolveArray(ctx, doc, kidsObj)
			if err != nil {
				doc.Logger.Debug("resolving JS name tree /Kids", slog.Any("err", err))
			}
			return kids, down, nil
		}
		return nil, down, leafScripts(ctx, doc, nodeDict["Names"], scripts, &total)
	})
}

// leafScripts collects the scripts of the /Names array of one leaf, which
// alternates a name and an action.
func leafScripts(ctx context.Context, doc *document.Document, namesObj ast.PdfObject, scripts *[]string, total *int) error {
	names, err := document.ResolveArray(ctx, doc, namesObj)
	if err != nil {
		doc.Logger.Debug("resolving JS name tree /Names", slog.Any("err", err))
		return nil
	}
	for i := 1; i < len(names); i += 2 {
		actionDict, err := document.ResolveDict(ctx, doc, names[i])
		if err != nil || actionDict == nil {
			continue
		}
		jsObj, ok := javaScriptEntry(ctx, doc, actionDict)
		if !ok {
			continue
		}
		if text, ok := actionScript(ctx, doc, jsObj); ok {
			if err := addScript(scripts, total, text); err != nil {
				return err
			}
		}
	}
	return nil
}
