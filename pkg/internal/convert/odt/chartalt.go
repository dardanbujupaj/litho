package odt

import (
	"cmp"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// objectAlt returns the description of the chart the draw:object obj
// embeds (ODF 1.3 Part 3, 10.4.6), whose replacement picture the frame
// draws, and the language that description is in: the sentence
// [chart.AltText] derives from the chart's model, in English, and "en"
// when the document's language is another ([chart.AltTextLang]). It
// returns "" for an object that is no chart or does not parse: its
// picture then stays without a description, as without the option. The
// chart is read for its description alone; the page draws the
// replacement picture either way, so the chart's warnings are not
// reported.
func (b *builder) objectAlt(obj *odf.Element) (string, string) {
	c, err := b.chartOf(obj)
	if err != nil || c == nil {
		// A chart that does not parse is described by nothing; its
		// replacement picture still draws. An error that ends the
		// conversion is recorded.
		b.stop(err)
		return "", ""
	}
	return b.chartAlt(c)
}

// chartAlt returns the description of the chart c and its language.
func (b *builder) chartAlt(c *chart.Chart) (string, string) {
	t, _ := b.paraStyle("Standard")
	return chart.AltText(c), chart.AltTextLang(cmp.Or(t.langTag(), b.defaultLang))
}

// chartResult is a chart read, or why it does not read.
type chartResult struct {
	c   *chart.Chart
	err error
}

// chartOf returns the chart the draw:object obj embeds or links in the
// package, nil without an error for an object that is no chart. A chart is
// read once, however many frames show it and however often a header holding
// it is laid out.
func (b *builder) chartOf(obj *odf.Element) (*chart.Chart, error) {
	// key is the inline document or the folder of the package.
	var key any
	var read func() (*chart.Chart, error)
	if inline := obj.Child(odf.NSOffice, "document"); inline != nil {
		if inline.A(odf.NSOffice, "mimetype") != odf.MimeChart {
			return nil, nil
		}
		key, read = inline, func() (*chart.Chart, error) { return odf.ChartFromDocument(b.ctx, inline, inline) }
	} else {
		dir := strings.TrimSuffix(strings.TrimPrefix(obj.A(odf.NSXLink, "href"), "./"), "/")
		if dir == "" || strings.Contains(dir, "://") || (b.pkg.MediaType(dir+"/") != odf.MimeChart && b.pkg.MediaType(dir) != odf.MimeChart) {
			return nil, nil
		}
		key, read = dir, func() (*chart.Chart, error) { return odf.ParseChart(b.ctx, b.pkg, dir) }
	}
	if r, ok := b.charts[key]; ok {
		return r.c, r.err
	}
	c, err := read()
	if b.charts == nil {
		b.charts = map[any]chartResult{}
	}
	b.charts[key] = chartResult{c, err}
	return c, err
}
