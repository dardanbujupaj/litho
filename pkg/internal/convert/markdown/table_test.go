package markdown

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRender_CountsTheRowsThatLoseCells checks each count against the table
// the parser builds: a row counts when text of it is not in the HTML.
func TestRender_CountsTheRowsThatLoseCells(t *testing.T) {
	t.Parallel()
	const head = "|a|b|\n|-|-|\n"
	for name, tc := range map[string]struct {
		src  string
		want cutRows
	}{
		"full rows":              {head + "|c|d|\n|c|d\nc|d|\n", 0},
		"short row":              {head + "|c|\n", 0},
		"one more cell":          {head + "|c|d|LOST|\n", 1},
		"without outer pipes":    {"a | b\n--|:-:\nc | d | LOST\n", 1},
		"empty cells":            {head + "|c|d| | |\n", 0},
		"escaped pipe":           {head + "|c \\| d|e|\n", 0},
		"pipe in a code span":    {head + "|`c | d`|e|\n", 0},
		"pipe in a longer span":  {head + "|``c ` | d``|e|\n", 0},
		"open code span":         {head + "|`c|d|LOST|\n", 1},
		"cells spanned":          {head + "|c||d|LOST|\n", 1},
		"rows after the table":   {head + "|c|d|\n\nx|y|z\n", 0},
		"two tables":             {head + "|c|d|LOST|\n\n" + head + "|c|d|LOST|\n|c|d|LOST|\n", 3},
		"in a quote":             {"> |a|b|\n> |-|-|\n> |c|d|LOST|\n", 1},
		"in a list":              {"- x\n\n    |a|b|\n    |-|-|\n    |c|d|LOST|\n", 1},
		"after a paragraph":      {"text\n\n" + head + "|c|d|LOST|\n", 1},
		"a longer header":        {"|a|b|c|\n|-|-|\n|c|d|LOST|\n", 1},
		"an indented delimiter":  {"|a|b|\n  |-|-|\n|c|d|e|\n", 0},
		"no table":               {"|a|b|\ntext\n|c|d|e|\n", 0},
		"in a fence":             {"```\n" + head + "|c|d|e|\n```\n", 0},
		"in indented code":       {"    |a|b|\n    |-|-|\n    |c|d|e|\n", 0},
		"without a header":       {"|-|-|\n|c|d|LOST|\n", 1},
		"line ends of Windows":   {strings.ReplaceAll(head+"|c|d|\n", "\n", "\r\n"), 0},
		"no line end at the end": {head + "|c|d|LOST|", 1},
	} {
		out, err := render(t.Context(), []byte(tc.src))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if out.cut != tc.want {
			t.Errorf("%s: %d rows, want %d", name, out.cut, tc.want)
		}
		if lost := strings.Contains(tc.src, "LOST") && !strings.Contains(string(out.body), "LOST"); lost != (tc.want > 0) {
			t.Errorf("%s: lost %v, %d rows counted: %s", name, lost, tc.want, out.body)
		}
	}
}

func TestConvert_ReportsTheRowsThatLoseCells(t *testing.T) {
	t.Parallel()
	const table = "|a|b|\n|-|-|\n|c|d|LOST|\n"
	fsys := fstest.MapFS{"part.md": {Data: []byte(table)}}
	doc, err := Convert(t.Context(), strings.NewReader(table), ahem(t), Options{
		HTML: html.Options{Resources: fsys}, Template: `{{ toHTML }}{{ toHTML "part.md" }}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range doc.Warnings {
		if w.Code == warn.ContentUnsupported && w.Effect == warn.Omitted {
			got = append(got, w.Message)
		}
	}
	if len(got) != 2 || !strings.Contains(got[1], "part.md") {
		t.Errorf("warnings %q, want one of the source and one of part.md", got)
	}
}
