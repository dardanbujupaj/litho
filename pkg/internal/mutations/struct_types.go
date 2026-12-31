package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// Structure namespaces (ISO 32000-2, 14.8.6): the PDF 1.7 namespace, the
// default for an element with no /NS, and the PDF 2.0 namespace.
const (
	pdf17StructNamespace = "http://iso.org/pdf/ssn"
	pdf20StructNamespace = "http://iso.org/pdf2/ssn"
)

// rootDocument returns the root's only kid of standard type Document (see
// [isDocumentElement]), zero when it holds none, several, or one written
// directly into /K, which no element can name as its parent.
//
// ISO 14289-2, 8.2.5.2 asks for the root's only kid to be a Document element,
// and ISO/TS 32005, Table 5 for the root to hold exactly one. A source whose
// root holds one describes its content as that document's, which is where the
// output puts what the source carries (see [structOutput.add]).
func rootDocument(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, root ast.PdfDict) ast.PdfIndirectRef {
	return onlyDocument(rootDocuments(ctx, alloc, doc, root))
}

// rootDocuments returns the root's kids of standard type Document.
func rootDocuments(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, root ast.PdfDict) ast.PdfArray {
	var found ast.PdfArray
	documents := make(map[structType]bool)
	for _, kid := range structKidList(ctx, alloc, doc, root["K"]) {
		elem, err := resolveDictAllocFirst(ctx, alloc, doc, kid)
		if err != nil || elem == nil || !isDocumentElement(ctx, alloc, doc, root, elem, documents) {
			continue
		}
		found = append(found, kid)
	}
	return found
}

// onlyDocument returns the reference documents holds, zero when it holds none,
// several, or an element written directly.
func onlyDocument(documents ast.PdfArray) ast.PdfIndirectRef {
	if len(documents) != 1 {
		return ast.PdfIndirectRef{}
	}
	ref, _ := documents[0].(ast.PdfIndirectRef)
	return ref
}

// structType is a structure type: its name, and the URI and the object number
// of the namespace it belongs to, "" and 0 for the default one.
type structType struct {
	name ast.PdfName
	uri  string
	num  int
}

// isDocumentElement reports whether elem, an element of the tree whose root
// is root, has the standard structure type Document (ISO 32000-1, 14.8.4.2;
// ISO 32000-2, 14.8.4.3), directly or through role mapping: the root's
// /RoleMap for an element in the default namespace (ISO 32000-1, 14.7.3), and
// the /RoleMapNS of its namespace for one that names one (ISO 32000-2,
// 14.7.4.2, Table 356). A mapping that leads back to a type it left has none.
// known keeps the answer for each type on the way.
func isDocumentElement(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, root, elem ast.PdfDict, known map[structType]bool) bool {
	type link struct {
		structType
		ns ast.PdfDict
	}
	at := func(name ast.PdfName, ns ast.PdfDict, nsObj ast.PdfObject) link {
		ref, _ := nsObj.(ast.PdfIndirectRef)
		return link{structType{name, namespaceURI(ctx, alloc, doc, ns), ref.ObjectNum}, ns}
	}
	s, isName := elem["S"].(ast.PdfName)
	if !isName {
		return false
	}
	ns, _ := resolveDictAllocFirst(ctx, alloc, doc, elem["NS"])
	roleMap, _ := resolveDictAllocFirst(ctx, alloc, doc, root["RoleMap"])
	return treewalk.Follow(ctx, known, at(s, ns, elem["NS"]), func(l link) (structType, bool) { return l.structType, true }, func(l link) (_ link, isDocument, done bool) {
		if l.name == "Document" && (l.uri == "" || l.uri == pdf17StructNamespace || l.uri == pdf20StructNamespace) {
			return link{}, true, true
		}
		mapped := roleMap[l.name]
		if l.ns != nil {
			roleMapNS, _ := resolveDictAllocFirst(ctx, alloc, doc, l.ns["RoleMapNS"])
			mapped = roleMapNS[l.name]
		}
		resolved, _ := resolveAllocFirst(ctx, alloc, doc, mapped)
		switch v := resolved.(type) {
		case ast.PdfName:
			// A plain name maps into the default namespace.
			return at(v, nil, nil), false, false
		case ast.PdfArray:
			if len(v) < 2 {
				break
			}
			name, isName := v[0].(ast.PdfName)
			target, err := resolveDictAllocFirst(ctx, alloc, doc, v[1])
			if isName && err == nil {
				return at(name, target, v[1]), false, false
			}
		}
		return link{}, false, true
	}, false)
}

// namespaceURI returns the /NS string of a namespace dictionary, "" for none.
func namespaceURI(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, ns ast.PdfDict) string {
	if ns == nil {
		return ""
	}
	obj, err := resolveAllocFirst(ctx, alloc, doc, ns["NS"])
	if err != nil {
		return ""
	}
	s, _ := obj.(ast.PdfString)
	return document.DecodePdfString(s)
}
