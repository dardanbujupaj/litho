package odf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// openObjects opens a package that holds the entries of its objects, name
// then body, beside its content.
func openObjects(t *testing.T, ctx context.Context, entries ...string) *Package {
	t.Helper()
	pkg, err := Open(ctx, zipOf(t, append([]string{"mimetype", MimeSpreadsheet, "content.xml", minimalContent}, entries...)...), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// TestParseChart_ReadsARepeatedChartTwiceAtMost checks that a chart its
// document names many times is one chart from its second reading on, that a
// caller sets the fields of its copy alone, and that the budget holds none of
// the charts' trees.
func TestParseChart_ReadsARepeatedChartTwiceAtMost(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	pkg := openObjects(t, ctx, "Object 1/content.xml", chartContent(chartStyles, "bar", "", `<chart:axis chart:dimension="x"/><chart:axis chart:dimension="y"/>`+series))
	if _, err := ParseChart(ctx, pkg, "./Object 1"); err != nil {
		t.Fatal(err)
	}
	second, err := ParseChart(ctx, pkg, "Object 1/")
	if err != nil {
		t.Fatal(err)
	}
	held := mem.Held()
	for range 100 {
		c, err := ParseChart(ctx, pkg, "./Object 1")
		if err != nil {
			t.Fatal(err)
		}
		if c == second || c.Axes[0] == second.Axes[0] || c.Groups[0] != second.Groups[0] {
			t.Fatal("want a copy of the chart and its axes that shares the groups")
		}
		c.OmitHidden, c.Axes[0].Format = true, "0%"
		if second.OmitHidden || second.Axes[0].Format == "0%" {
			t.Fatal("the fields of one copy are those of another")
		}
	}
	if got := mem.Held(); got != held {
		t.Errorf("100 more readings hold %d bytes more", got-held)
	}
	root, tree, err := pkg.parseFile(ctx, "Object 1/content.xml")
	if err != nil || root == nil {
		t.Fatal(err)
	}
	before := mem.Held()
	tree.Keep(0)
	if cost := before - mem.Held(); held > cost {
		t.Errorf("two readings of the chart hold %d bytes, over one tree of %d", held, cost)
	}
}

// TestParseChart_ReportsStylesThatDoNotParse checks that a chart whose styles
// document does not parse reads with a warning, and one without any does with
// none.
func TestParseChart_ReportsStylesThatDoNotParse(t *testing.T) {
	ctx := context.Background()
	content := chartContent(chartStyles, "bar", "", series)
	pkg := openObjects(t, ctx, "a/content.xml", content, "a/styles.xml", "<broken", "b/content.xml", content)
	for dir, want := range map[string]int{"a": 1, "b": 0} {
		c, err := ParseChart(ctx, pkg, dir)
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, w := range c.Warnings {
			if w.Code == warn.PartMalformed {
				got++
			}
		}
		if got != want {
			t.Errorf("%s: %d warnings of its styles, want %d", dir, got, want)
		}
	}
}

// TestParseFile_ParsesAMalformedEntryOnce checks that an entry that does not
// parse gives the same error however many times it is asked for.
func TestParseFile_ParsesAMalformedEntryOnce(t *testing.T) {
	pkg := openObjects(t, context.Background(), "Object 1/content.xml", "<broken")
	_, first := pkg.ParseFile(context.Background(), "Object 1/content.xml")
	_, second := pkg.ParseFile(context.Background(), "./Object 1/content.xml")
	if !errors.Is(first, office.ErrMalformed) || first != second {
		t.Errorf("errors %v and %v, want the same one", first, second)
	}
}

// TestParseXML_RefusesADeepDocument checks that a part nested past
// MaxConvertDepth ends the conversion with an error naming it, also for a
// reader that goes on without a part it cannot read.
func TestParseXML_RefusesADeepDocument(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertDepth: 100})
	defer done()
	if _, err := ParseXML(ctx, []byte(strings.Repeat("<a>", 101)+strings.Repeat("</a>", 101))); limits.Field(err) != "MaxConvertDepth" {
		t.Errorf("error %v, want one naming MaxConvertDepth", err)
	}
	if limits.Field(mem.Err()) != "MaxConvertDepth" {
		t.Errorf("the budget's error is %v, want the refusal", mem.Err())
	}
}

// cutReader returns the bytes of r, then an error that wraps io.EOF.
type cutReader struct{ r io.Reader }

func (c cutReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if err != nil {
		err = fmt.Errorf("the file was cut: %w", err)
	}
	return n, err
}

// TestParseXML_FailsOnAReadErrorThatWrapsTheEnd checks that a read that fails
// with an error wrapping io.EOF does not pass for the end of the document.
func TestParseXML_FailsOnAReadErrorThatWrapsTheEnd(t *testing.T) {
	root, _, err := parseXML(context.Background(), office.NewTokenReader(cutReader{strings.NewReader("<a><b/>")}, nil))
	if !errors.Is(err, office.ErrMalformed) {
		t.Errorf("%v read with error %v, want %v", root, err, office.ErrMalformed)
	}
}

// TestMediaType_TakesTheFirstEntryListed checks that a name the manifest lists
// twice, a directory spelled with its slash and without, has the media type of
// its first entry.
func TestMediaType_TakesTheFirstEntryListed(t *testing.T) {
	entry := func(path, media string) string {
		return `<manifest:file-entry manifest:full-path="` + path + `" manifest:media-type="` + media + `"/>`
	}
	pkg := openObjects(t, context.Background(), "META-INF/manifest.xml",
		`<manifest:manifest xmlns:manifest="`+NSManifest+`">`+entry("Object 1/", MimeChart)+entry("Object 1", "text/xml")+entry("b", "")+entry("./b", "text/xml")+`</manifest:manifest>`)
	for name, want := range map[string]string{"Object 1": MimeChart, "./Object 1/": MimeChart, "b": "", "c": ""} {
		if got := pkg.MediaType(name); got != want {
			t.Errorf("the media type of %s is %q, want %q", name, got, want)
		}
	}
}
