package warn

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// omitsPastLimits lists the packages and files under pkg that still report
// a limit reached with content left out.
var omitsPastLimits = []string{
	"internal/convert/docx",
	"internal/convert/odp",
	"internal/convert/odt",
	"internal/convert/office/singlepage.go", // docx and odt
	"internal/convert/pptx",
	"internal/convert/slides",
	"internal/omml",
}

// unlistedWarnings lists the files whose limit is that of a report's
// warnings: they say that more were met, and no content is left out.
var unlistedWarnings = []string{"pdf/convert.go", "pdf/convert_email.go"}

// TestLimitReached_NeverOmits checks that no call and no literal names both
// [LimitReached] and [Omitted]: past a limit the conversion fails, naming
// the setting that raises it where one does, or shows the content another
// way ([Approximated]). A place of omitsPastLimits that no longer does is
// reported too, to be taken off the list.
func TestLimitReached_NeverOmits(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	met := map[string]bool{}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); rel == "internal/warn/warn.go" {
			return nil // the list of every code
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var args []ast.Expr
			switch n := n.(type) {
			case *ast.CallExpr:
				args = n.Args
			case *ast.CompositeLit:
				args = n.Elts
			}
			var limit, omitted bool
			for _, a := range args {
				if kv, ok := a.(*ast.KeyValueExpr); ok {
					a = kv.Value
				}
				name := typeName(a)
				limit = limit || strings.HasSuffix(name, "LimitReached")
				omitted = omitted || strings.HasSuffix(name, "Omitted")
			}
			if !limit || !omitted {
				return true
			}
			for _, known := range []string{rel, path.Dir(rel)} {
				if slices.Contains(omitsPastLimits, known) || slices.Contains(unlistedWarnings, known) {
					met[known] = true
					return true
				}
			}
			t.Errorf("%s: a limit reached leaves content out", fset.Position(n.Pos()))
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, known := range slices.Concat(omitsPastLimits, unlistedWarnings) {
		if !met[known] {
			t.Errorf("%s leaves nothing out past a limit: take it off the list", known)
		}
	}
}
