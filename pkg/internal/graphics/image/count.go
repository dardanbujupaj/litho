package image

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// CountResourceImages counts the images [ExtractImagesRecursive] lists for a
// page whose resource dictionary is resources, its annotations aside: the
// image XObjects resources names, and those of the forms and nested
// resources it reaches. A caller that rewrites a page's resources compares
// the counts before and after to know how many images the page stops
// listing. It fails, rather than count short, when ctx is done, when a limit
// refuses what the walk reads and when forms nest past
// [limits.MaxFormDepthCeiling].
func CountResourceImages(ctx context.Context, doc *document.Document, resources ast.PdfDict) (_ int, err error) {
	ctx, end := limits.Whole(ctx)
	defer end(&err)
	n := 0
	walk := &imageWalk{seen: make(map[int]bool)}
	walkImages(ctx, doc, resources, walk, 0, func(name string, _ int, stream ast.PdfStream, res ast.PdfDict) bool {
		if _, ok := imageMeta(ctx, doc, name, 0, stream, colorContext{resources: res}); ok {
			n++
		}
		return true
	})
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if walk.deeper {
		return 0, errFormsTooDeep
	}
	return n, nil
}
