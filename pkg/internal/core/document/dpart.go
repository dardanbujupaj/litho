package document

import (
	"context"
	"fmt"
	"log/slog"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// ResolveDPartMap returns the Document Part Metadata (DPM) of the pages the
// catalog's /DPartRoot tree lists, keyed by [Page] object number. A page
// inherits the entries of its ancestors, and the nearest node wins. Only string
// and name values are kept. Pages can share a map: copy one before changing it.
//
// The map is nil when the catalog has no /DPartRoot. A /DPartRoot that does not
// resolve or is not a dictionary is an error. Below it, what does not read is
// left out and logged at Debug. A walk that ctx ends returns the entries
// gathered so far and no error: a caller that needs them all checks ctx.Err().
func ResolveDPartMap(ctx context.Context, doc *Document) (map[int]map[string]string, error) {
	catalog, err := ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, err
	}

	dprObj, ok := catalog.Dict["DPartRoot"]
	if !ok {
		return nil, nil
	}

	dprDict, err := ResolveDict(ctx, doc, dprObj)
	if err != nil {
		return nil, err
	}
	if dprDict == nil {
		return nil, fmt.Errorf("DPartRoot is not a dictionary")
	}

	pageDPMMap := make(map[int]map[string]string)

	// A DPart node may name itself or an ancestor as its kid. The cycle guard
	// inside ResolveObject is per-resolution, so re-resolving that reference
	// from a fresh frame succeeds every time: unguarded, the recursion exhausts
	// the goroutine stack, a fatal runtime error that the recover() at a
	// pkg/pdf entry point cannot convert into an error.
	//
	// The visited set walks each DPart object once. It holds the /K arrays
	// written as objects of their own too: direct DPart nodes that each name
	// their own array again close a cycle through no node's object number.
	visited := make(map[int]bool)
	if ref, ok := dprObj.(ast.PdfIndirectRef); ok {
		visited[ref.ObjectNum] = true
	}
	traverseDPart(ctx, doc, dprDict, make(map[string]string), pageDPMMap, visited)

	return pageDPMMap, nil
}

func traverseDPart(ctx context.Context, doc *Document, node ast.PdfDict, inheritedDPM map[string]string, pageDPMMap map[int]map[string]string, visited map[int]bool) {
	if ctx.Err() != nil {
		return
	}
	currentDPM := withDPM(ctx, doc, node["DPM"], inheritedDPM)

	if kObj, ok := node["K"]; ok {
		kRes, err := ResolveObject(ctx, doc, kObj)
		if err != nil {
			doc.Logger.Debug("resolving DPart /K object", slog.Any("err", err))
		}
		if kArr, ok := kRes.(ast.PdfArray); ok {
			// A /K array written as an object of its own is walked once, as
			// a node is: the direct nodes it holds can each name it again as
			// their /K, and nothing else would stop that recursion.
			if VisitedBefore(kObj, visited) {
				kArr = nil
			}
			for _, kid := range kArr {
				var kidRef ast.PdfIndirectRef
				if ref, ok := kid.(ast.PdfIndirectRef); ok {
					kidRef = ref
				}

				kidDict, err := ResolveDict(ctx, doc, kid)
				if err != nil {
					doc.Logger.Debug("resolving DPart kid dict", slog.Any("err", err))
				}
				if kidDict != nil {
					isPage := false
					if tObj, ok := kidDict["Type"]; ok {
						tName, err := ResolveName(ctx, doc, tObj)
						if err != nil {
							doc.Logger.Debug("resolving DPart kid type", slog.Any("err", err))
						}
						if tName == "Page" {
							isPage = true
						}
					}

					if isPage {
						if kidRef.ObjectNum != 0 {
							pageDPMMap[kidRef.ObjectNum] = currentDPM
						}
					} else if enterDPart(visited, kidRef.ObjectNum) {
						traverseDPart(ctx, doc, kidDict, currentDPM, pageDPMMap, visited)
					}
				}
			}
		} else if kDict, ok := kRes.(ast.PdfDict); ok {
			var kObjNum int
			if ref, ok := kObj.(ast.PdfIndirectRef); ok {
				kObjNum = ref.ObjectNum
			}
			if enterDPart(visited, kObjNum) {
				traverseDPart(ctx, doc, kDict, currentDPM, pageDPMMap, visited)
			}
		}
	}
}

// enterDPart reports whether the walk may descend into a node, marking it
// visited when it may. A node with no object number is a direct dictionary:
// direct values cannot name themselves, so they close no cycle and need no mark.
func enterDPart(visited map[int]bool, objNum int) bool {
	if objNum == 0 {
		return true
	}
	if visited[objNum] {
		return false
	}
	visited[objNum] = true
	return true
}

// withDPM returns inherited with the string and name values of the /DPM
// dictionary dpmObj names laid over it, in a map of its own, and inherited
// itself when dpmObj names no dictionary.
func withDPM(ctx context.Context, doc *Document, dpmObj ast.PdfObject, inherited map[string]string) map[string]string {
	dict, err := ResolveDict(ctx, doc, dpmObj)
	if err != nil {
		doc.Logger.Debug("resolving DPart /DPM dict", slog.Any("err", err))
	}
	if dict == nil {
		return inherited
	}
	dpm := make(map[string]string, len(inherited)+len(dict))
	maps.Copy(dpm, inherited)
	for k, v := range dict {
		value, err := ResolveObject(ctx, doc, v)
		if err != nil {
			doc.Logger.Debug("resolving DPM value", slog.String("key", string(k)), slog.Any("err", err))
		}
		switch value := value.(type) {
		case ast.PdfString:
			dpm[string(k)] = DecodePdfString(value)
		case ast.PdfName:
			dpm[string(k)] = string(value)
		}
	}
	return dpm
}
