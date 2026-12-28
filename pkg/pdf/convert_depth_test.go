package pdf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_NestedToTheCeiling converts sources nested as deep as the
// highest limit lets them, on half the stack a 32-bit platform gives a
// goroutine, and shows what lies deepest. The race detector, whose frames are
// about twice as large, has a stack that doubles once more. HTML stops at its parser's 512, and
// names no limit to raise.
func TestConvert_NestedToTheCeiling(t *testing.T) {
	stack := 125 << 20
	if raceEnabled {
		stack *= 2
	}
	defer debug.SetMaxStack(debug.SetMaxStack(stack))
	const ceiling, html = limits.MaxConvertDepthCeiling, 512
	type source struct {
		name string
		from func(io.Reader, ...ConvertOption) *Conversion
		data []byte
		// drawn marks a source that shows no text.
		drawn bool
	}
	byName := map[string]everyFormat{}
	var sources []source
	for _, f := range everyFormats {
		byName[f.constructor] = f
		if f.nested == nil {
			continue
		}
		levels := ceiling
		if slices.Contains([]string{"FromHTML", "FromMarkdown", "FromEPUB", "FromMSG"}, f.constructor) {
			levels = html
			_, err := f.from(bytes.NewReader(f.nested(t, html+1)), WithConvertFontDirs(convertFontDir(t))).WriteTo(t.Context(), io.Discard)
			var limit *LimitError
			if !errors.Is(err, ErrConvertInputTooLarge) || errors.As(err, &limit) {
				t.Errorf("%s: %d levels: %v, want ErrConvertInputTooLarge without a limit", f, html+1, err)
			}
		}
		sources = append(sources, source{f.String(), f.from, f.nested(t, levels), f.drawn})
	}
	add := func(constructor, name string, data []byte) {
		sources = append(sources, source{constructor + " " + name, byName[constructor].from, data, false})
	}
	add("FromDOCX", "tables", wordDOCX(t, nestedTables(ceiling, "")))
	add("FromDOCX", "links", wordDOCX(t, `<w:p>`+wrapped(ceiling-5, `<w:hyperlink w:anchor="a">`, `</w:hyperlink>`, `<w:r><w:t>page1</w:t></w:r>`)+`</w:p>`))
	add("FromODT", "tables", []byte(wordODT("", wrapped((ceiling-4)/3, `<table:table><table:table-row><table:table-cell>`, `</table:table-cell></table:table-row></table:table>`, `<text:p>page1</text:p>`))))
	add("FromODP", "lists", []byte(presentationODP(`<draw:page draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="3cm"><draw:text-box>`+
		wrapped((ceiling-7)/2, `<text:list><text:list-item>`, `</text:list-item></text:list>`, `<text:p>page1</text:p>`)+`</draw:text-box></draw:frame></draw:page>`)))
	for _, s := range sources {
		var out bytes.Buffer
		rep, err := s.from(bytes.NewReader(s.data), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(models.Limits{MaxConvertDepth: ceiling})).WriteTo(t.Context(), &out)
		if err != nil {
			t.Errorf("%s: %v", s.name, err)
			continue
		}
		for _, w := range rep.Warnings {
			if w.Effect == models.EffectOmitted && w.Code == models.WarningLimitReached {
				t.Errorf("%s: %s", s.name, w.Message)
			}
		}
		if text := firstPageText(t, out.Bytes()); !s.drawn && !strings.Contains(text, "page1") {
			t.Errorf("%s: the page shows %q", s.name, text)
		}
	}
}

// TestConvert_DeepTablesStopAtTheDeadline lays out tables nested to the
// highest limit, each of which a page breaks through, within the deadline.
func TestConvert_DeepTablesStopAtTheDeadline(t *testing.T) {
	t.Parallel()
	const deadline = 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	defer cancel()
	src := wordDOCX(t, nestedTables(limits.MaxConvertDepthCeiling, `<w:p><w:r><w:t>a</w:t></w:r></w:p>`))
	start := time.Now()
	_, err := FromDOCX(bytes.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(models.Limits{MaxConvertDepth: limits.MaxConvertDepthCeiling})).WriteTo(ctx, io.Discard)
	if late := time.Since(start) - deadline; !errors.Is(err, context.DeadlineExceeded) || late > testlimit.Duration(500*time.Millisecond) {
		t.Errorf("%v, %v past the deadline", err, late)
	}
}

// nestedTables returns WordprocessingML tables nested in one another, levels
// elements deep in a document, each cell opening with before.
func nestedTables(levels int, before string) string {
	return wrapped((levels-5)/3, `<w:tbl><w:tblPr><w:tblCellMar><w:left w:w="0"/><w:right w:w="0"/></w:tblCellMar></w:tblPr><w:tblGrid><w:gridCol w:w="5000"/></w:tblGrid><w:tr><w:tc>`+before, `</w:tc></w:tr></w:tbl><w:p/>`, `<w:p><w:r><w:t>page1</w:t></w:r></w:p>`)
}

// TestConvert_NamesNoLimitAtItsCeiling checks that a source nested past
// MaxConvertDepth names the field to raise, and no field once it is at its
// ceiling, where no caller can raise it.
func TestConvert_NamesNoLimitAtItsCeiling(t *testing.T) {
	t.Parallel()
	for _, levels := range []int{limits.MaxConvertDepthCeiling - 1, limits.MaxConvertDepthCeiling} {
		data := wordODT("", wrapped(levels, `<text:section>`, `</text:section>`, `<text:p>x</text:p>`))
		_, err := FromODT(strings.NewReader(data), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(models.Limits{MaxConvertDepth: levels})).WriteTo(t.Context(), io.Discard)
		var limit *LimitError
		named := errors.As(err, &limit)
		if !errors.Is(err, ErrConvertInputTooLarge) || named != (levels < limits.MaxConvertDepthCeiling) || named != strings.Contains(err.Error(), "raise") {
			t.Errorf("limit %d: %v", levels, err)
		}
	}
}
