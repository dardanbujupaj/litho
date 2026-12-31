package markdown

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"

	md "github.com/gomarkdown/markdown"
	"github.com/gomarkdown/markdown/ast"
	mdhtml "github.com/gomarkdown/markdown/html"
	"github.com/gomarkdown/markdown/parser"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/textfile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Options parametrises a Markdown conversion.
type Options struct {
	// HTML are the options the rendered document converts with.
	HTML html.Options
	// Template is the HTML document the Markdown renders into, a template
	// of html/template in which {{ toHTML }} is the rendered Markdown and
	// {{ .Title }} the text of its first heading (see the package
	// documentation). Empty is [DefaultTemplate].
	Template string
}

// Convert lays the Markdown document src out as a Document.
//
// It checks opts.Template first and fails with an error wrapping
// [typeset.ErrInvalidOptions] when the template does not parse or is refused,
// before src is read. It then reads src to its end, at most
// opts.MaxInputBytes bytes ([html.DefaultMaxInputBytes] when zero), and
// returns an error wrapping [limits.ErrInputTooLarge] past them, before
// anything is rendered; src is never closed. The document the template
// renders is capped at the ceiling of the input budget,
// [limits.MaxConvertInputBytesCeiling], past which it fails with
// [limits.ErrInputTooLarge], and is converted by [html.Convert] with opts
// under that ceiling, failing as html.Convert does. A cap out of range, or
// an error executing the template, fails with [typeset.ErrInvalidOptions].
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, o Options) (*typeset.Document, error) {
	// The instances of variable fonts the conversion draws belong to it.
	fonts = fonts.ForConversion()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := o.HTML
	maxBytes := opts.MaxInputBytes
	if maxBytes == 0 {
		maxBytes = html.DefaultMaxInputBytes
	}
	if maxBytes < 0 || maxBytes > limits.MaxConvertInputBytesCeiling {
		return nil, fmt.Errorf("%w: input cap %d is not in [1, %d]", typeset.ErrInvalidOptions, maxBytes, int64(limits.MaxConvertInputBytesCeiling))
	}
	tmpl, err := parseTemplate(o.Template)
	if err != nil {
		return nil, err
	}
	data, err := office.ReadAll(ctx, src, maxBytes)
	if err != nil {
		return nil, err
	}
	size := int64(len(data))
	data, warnings, err := decode(ctx, data)
	if err != nil {
		return nil, err
	}
	main, err := render(ctx, data)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, main.warnings()...)
	title := main.title
	mem := limits.BudgetFrom(ctx)
	// The rendered HTML is garbage once the template wrote it into page.
	held := int64(len(main.body))
	defer func() { mem.Release(held) }()
	in := inserts{
		source: part{html: template.HTML(main.body), size: size}, //nolint:gosec // the rendered Markdown is the document itself; litho runs no script
		files:  make(map[string]part, len(tmpl.files)),
		max:    maxBytes,
	}
	read := size
	for _, path := range tmpl.files {
		f, heading, err := renderFile(ctx, opts.Resources, path, read, maxBytes)
		if err != nil {
			return nil, err
		}
		for _, w := range f.warnings {
			w.Message = fmt.Sprintf("the Markdown file %s: %s", warn.Shown(path), w.Message)
			warnings = append(warnings, w)
		}
		held += int64(len(f.html))
		read += f.size
		in.files[path] = f
		if title == "" {
			title = heading
		}
	}
	page, charged, err := tmpl.render(ctx, in, title, limits.MaxConvertInputBytesCeiling)
	mem.Release(held)
	held = 0
	if err != nil {
		return nil, err
	}
	defer mem.Release(charged)
	opts.MaxInputBytes = limits.MaxConvertInputBytesCeiling
	doc, err := html.Convert(ctx, bytes.NewReader(page), fonts, opts)
	if err != nil {
		return nil, err
	}
	doc.Warnings = append(warnings, doc.Warnings...)
	return doc, nil
}

// decode returns the Markdown data as UTF-8 without a byte order mark, as
// [textfile.Decode] reads a text that names no encoding, with the warning
// for one it guessed. Data already so is returned as it is: a zero byte
// may be half a character of a text in UTF-16.
func decode(ctx context.Context, data []byte) ([]byte, []typeset.Warning, error) {
	if utf8.Valid(data) && !bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) && bytes.IndexByte(data, 0) < 0 {
		return data, nil, nil
	}
	out, guessed, err := textfile.Decode(ctx, data, "")
	if err != nil {
		return nil, nil, err
	}
	return []byte(out), guessed, nil
}

// renderFile reads and renders the Markdown file at path of fsys, and
// returns it with the text of its first heading. The conversion holds read
// bytes of Markdown so far, the source's and those of the files, and
// reads at most maxBytes in all. The file's bytes are charged to the budget
// while it renders; its HTML stays charged until the caller releases it.
// A file that does not load fails with an error wrapping
// [html.ErrResourceUnavailable], one past maxBytes with [limits.ErrInputTooLarge].
func renderFile(ctx context.Context, fsys fs.FS, path string, read, maxBytes int64) (part, string, error) {
	data, err := html.ReadResource(ctx, fsys, path, maxBytes-read)
	switch {
	case err != nil && ctx.Err() != nil:
		return part{}, "", err
	case err != nil:
		return part{}, "", fmt.Errorf("%w: the Markdown file %s: %w", html.ErrResourceUnavailable, warn.Shown(path), err)
	}
	if read+int64(len(data)) > maxBytes {
		return part{}, "", limits.InputPast(maxBytes, fmt.Errorf("%w: the source and the Markdown files are longer than %d bytes with %s", limits.ErrInputTooLarge, maxBytes, warn.Shown(path)))
	}
	mem := limits.BudgetFrom(ctx)
	if err := mem.Charge(int64(len(data)), "Markdown file"); err != nil {
		return part{}, "", err
	}
	size := int64(len(data))
	defer mem.Release(size)
	data, guessed, err := decode(ctx, data)
	if err != nil {
		return part{}, "", err
	}
	out, err := render(ctx, data)
	if err != nil {
		return part{}, "", err
	}
	return part{html: template.HTML(out.body), size: size, warnings: append(guessed, out.warnings()...)}, out.title, nil //nolint:gosec // the rendered Markdown is the document itself; litho runs no script
}

// astNodeCost is what one node of the parsed Markdown tree costs the
// conversion's memory budget while the tree is rendered: the node, 130 to
// 250 bytes on a 64-bit platform by its kind, and the slot its parent
// keeps. Its text points into the source, which the caller charges.
//
// # Corpus evidence
//
//   - probe, markdown: 20,000 paragraphs, list items, headings, quotes,
//     emphases, code spans, links, table rows and fenced code blocks parse
//     into trees of 130 to 242 bytes of live heap a node, a fenced block
//     the most; a list item is three nodes for four source bytes, 132
//     bytes of tree a byte (TestASTNodeCostCoversANode).
const astNodeCost = 256

// maxParseNesting is how deep the Markdown parser nests blocks and what is in
// their lines: gomarkdown's own maxNesting. What nests deeper it leaves out of
// its tree, and the conversion fails.
const maxParseNesting = 64

// errTooDeep fails a source that nests past [maxParseNesting].
var errTooDeep = fmt.Errorf("%w: Markdown nested more than %d levels deep", limits.ErrInputTooLarge, maxParseNesting)

// cutShort reports whether the parser stopped at n for its depth: a node made
// to hold others that holds none, as deep as the parser goes.
func cutShort(n ast.Node) bool {
	if n.AsLeaf() != nil || len(n.GetChildren()) > 0 {
		return false
	}
	depth := 0
	for p := n.GetParent(); p != nil && depth < maxParseNesting; p = p.GetParent() {
		depth++
	}
	return depth >= maxParseNesting-1
}

// freeNesting is how deep a line of Markdown nests in quotes and lists
// before the copies the parser makes of it are charged ([parseCost]).
// Memory guard, not spec-mandated: a document's quotes and lists nest a
// few levels, which the source's own charge covers.
const freeNesting = 4

// parseCost returns what parsing src holds past the source while it runs,
// as the budget counts it: the parser copies the content of a quote or a
// list item into a buffer of its own for each block it nests in, every
// level held at once, so a line nested d levels deep is copied d times,
// [maxParseNesting] at most. The levels within [freeNesting] are not
// counted. A line's depth is read from its start: each > marker, each
// list marker and every two columns of indentation.
//
// # Corpus evidence
//
//   - probe, markdown: 4.5 MB of quotes nested one level more each line
//     held 650 MiB of heap while gomarkdown parsed it, for two pages.
func parseCost(src []byte) int64 {
	cost := int64(0)
	for len(src) > 0 {
		line := src
		if i := bytes.IndexByte(src, '\n'); i >= 0 {
			line, src = src[:i+1], src[i+1:]
		} else {
			src = nil
		}
		depth, indent := 0, 0
	prefix:
		for i := 0; i < len(line) && depth < maxParseNesting; i++ {
			switch c := line[i]; {
			case c == ' ':
				indent++
			case c == '\t':
				indent += 4
			case c == '>', (c == '-' || c == '*' || c == '+') && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == '\t'):
				depth++
			case c >= '0' && c <= '9':
				// An ordered list marker: digits, then . or ) and a space.
				j := i
				for j < len(line) && line[j] >= '0' && line[j] <= '9' {
					j++
				}
				if j+1 >= len(line) || line[j] != '.' && line[j] != ')' || line[j+1] != ' ' && line[j+1] != '\t' {
					break prefix
				}
				depth, i = depth+1, j
			default:
				break prefix
			}
		}
		depth = min(depth+indent/2, maxParseNesting)
		if depth > freeNesting {
			cost += int64(len(line)) * int64(depth-freeNesting)
		}
	}
	return cost
}

// rendered is what a Markdown document renders to.
type rendered struct {
	// body is the HTML, title the text of the first heading.
	body  []byte
	title string
	// cut counts the table rows that lose cells ([cutRows]).
	cut cutRows
}

// warnings returns the warnings of the rendering.
func (r *rendered) warnings() []typeset.Warning {
	if r.cut == 0 {
		return nil
	}
	return []typeset.Warning{{
		Code: warn.ContentUnsupported, Effect: warn.Omitted,
		Message: fmt.Sprintf("the cells past the columns of their table were left out of %d table rows, as Markdown says: write \\| for a pipe inside a cell", r.cut),
	}}
}

// newParser returns gomarkdown's parser with the extensions the package
// documentation lists: its common ones, ordered lists that keep their first
// number, and no math inside a line. Nothing draws the math, and two prices
// in one sentence read as one formula. Math between $$ is kept: that rule is
// a block's, and it keeps the backslashes and the line breaks of its source.
func newParser() *parser.Parser {
	p := parser.NewWithExtensions(parser.CommonExtensions | parser.OrderedListStart)
	p.RegisterInline('$', nil)
	return p
}

// render returns the HTML the Markdown src renders to, the renderer's
// output at its defaults, and the text of its first heading. It charges
// the conversion's budget what the parser copies of deeply nested content
// while it parses ([parseCost]), the parsed tree while it renders it
// ([astNodeCost]), then the rendered body, which the caller releases once
// it drops the body.
func render(ctx context.Context, src []byte) (rendered, error) {
	mem := limits.BudgetFrom(ctx)
	copies := parseCost(src)
	if err := mem.Charge(copies, "the Markdown parser's copies"); err != nil {
		return rendered{}, err
	}
	var out rendered
	p := newParser()
	p.Opts.ParserHook = out.cut.block
	doc := md.Parse(src, p)
	mem.Release(copies)
	nodes, deep := int64(0), false
	ast.WalkFunc(doc, func(n ast.Node, entering bool) ast.WalkStatus {
		if entering {
			nodes++
			deep = deep || cutShort(n)
		}
		return ast.GoToNext
	})
	if deep {
		return rendered{}, errTooDeep
	}
	if err := mem.ChargeUnits(nodes, astNodeCost, "the Markdown tree"); err != nil {
		return rendered{}, err
	}
	defer mem.Release(nodes * astNodeCost)
	// The renderer markdown.ToHTML(src, p, nil) builds.
	opts := mdhtml.RendererOptions{Flags: mdhtml.CommonFlags}
	if root, ok := doc.(*ast.Document); ok && root.CommonMark {
		opts.Flags = mdhtml.UseXHTML
	}
	out.body = md.Render(doc, mdhtml.NewRenderer(opts))
	if err := mem.Charge(int64(len(out.body)), "rendered Markdown"); err != nil {
		return rendered{}, err
	}
	out.title = firstHeading(doc)
	return out, nil
}

// firstHeading returns the text of the document's first heading, its
// whitespace collapsed, "" without one.
func firstHeading(doc ast.Node) string {
	var heading ast.Node
	ast.WalkFunc(doc, func(n ast.Node, entering bool) ast.WalkStatus {
		if h, ok := n.(*ast.Heading); ok && entering {
			heading = h
			return ast.Terminate
		}
		return ast.GoToNext
	})
	if heading == nil {
		return ""
	}
	var b strings.Builder
	ast.WalkFunc(heading, func(n ast.Node, entering bool) ast.WalkStatus {
		if !entering {
			return ast.GoToNext
		}
		switch n.(type) {
		case *ast.Text, *ast.Code:
			b.Write(n.AsLeaf().Literal)
		case *ast.Softbreak, *ast.Hardbreak:
			b.WriteByte(' ')
		}
		return ast.GoToNext
	})
	t := strings.ToValidUTF8(b.String(), "�")
	return strings.Join(strings.Fields(t), " ")
}
