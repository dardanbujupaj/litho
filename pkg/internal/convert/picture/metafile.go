package picture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// metafile draws the EMF or WMF file data on a page of its own, as vector
// content tagged as a Figure: drawn by package metafile as an Office
// document's picture is. The page is the size the file states, an EMF's
// frame or a placeable WMF's box; a WMF that states none counts its units
// as CSS pixels, as an SVG file's view box does, scaled down to ten inches
// when they pass them ([metafile.Options.Standalone]). An EMF's title is
// the document's title and the figure's description.
//
// A file that draws nothing because its records do not read, or are EMF+
// records alone, fails as a file of a format litho does not read does: a
// blank page would hide it.
func (c *converter) metafile(ctx context.Context, data []byte, fonts *text.Fonts) error {
	mf, err := metafile.Parse(ctx, data, metafile.Options{Fonts: fonts, Standalone: true})
	switch {
	case errors.Is(err, metafile.ErrMalformed):
		return classified{sentinel: office.ErrMalformed, err: err}
	case err != nil:
		return err
	}
	c.pages++
	pw, ph, r := c.pageFor(mf.Width, mf.Height)
	fig := &typeset.StructElem{Role: "Figure", Alt: mf.Title}
	c.doc.Metadata.Title = mf.Title
	content := adopt(mf.Draw(ctx, r), fig)
	for _, w := range mf.Warnings() {
		if len(content) == 0 && (w.Code == warn.PictureUnreadable || w.Code == warn.PictureFormatUnsupported) {
			return fmt.Errorf("%w: %s", office.ErrMalformed, w.Message)
		}
		w.Page = c.pages
		c.doc.Warnings = append(c.doc.Warnings, w)
	}
	// The page holds the drawing until the document is written, in the
	// place of the picture, dropped here.
	mem := limits.BudgetFrom(ctx)
	mem.Release(mf.Held.Swap(0))
	if err := mem.Charge(typeset.ContentCost(content), "the drawing"); err != nil {
		return err
	}
	return c.addPage(ctx, &typeset.Page{Width: pw, Height: ph, Content: content, Fitted: c.fitted()}, fig)
}

// compressedHeadBytes is how much of a gzip-compressed file is expanded to
// tell its format: a metafile's header record, or the first character of
// an SVG file's text.
const compressedHeadBytes = 512

// compressed expands the gzip-compressed picture data, an .emz or a .wmz
// file as Office writes it or an .svgz one (SVG 1.1, 1.2), of one member or
// several (RFC 1952, 2.2), and returns its bytes, which it charges to the conversion's budget and the caller
// releases. Data that expands to anything else, or does not expand, returns
// nil. The expansion is held to the source cap, as the file it holds would
// be.
func (c *converter) compressed(ctx context.Context, data []byte) ([]byte, error) {
	src := bytes.NewReader(data)
	first, err := gzip.NewReader(src)
	if err != nil {
		return nil, nil //nolint:nilerr // not gzip data: the caller names what it is
	}
	first.Multistream(false)
	zr := &members{zr: first, src: src}
	head := make([]byte, compressedHeadBytes)
	n, err := io.ReadFull(zr, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, nil //nolint:nilerr // as above
	}
	head = head[:n]
	limit := c.opts.MaxInputBytes
	if limit <= 0 {
		limit = office.DefaultMaxInputBytes
	}
	name := metafile.Format(head)
	markup := name == "" && startsMarkup(head)
	switch {
	case markup:
		name = "SVG"
	case name == "":
		return nil, nil
	}
	out, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(head), zr), limit+1))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case markup && imagefile.Sniff(out) != imagefile.SVG:
		return nil, nil
	case int64(len(out)) > limit:
		return nil, limits.InputPast(limit, fmt.Errorf("%w: the gzip-compressed %s exceeds %d bytes once expanded", limits.ErrInputTooLarge, name, limit))
	case err != nil:
		return nil, fmt.Errorf("%w: gzip-compressed %s: %w", office.ErrMalformed, name, err)
	}
	if err := limits.BudgetFrom(ctx).Charge(int64(len(out)), "the source"); err != nil {
		return nil, err
	}
	return out, nil
}

// members reads the members of a gzip file one after the other, to the first
// bytes that start none: gzip ignores what follows the last one.
type members struct {
	zr   *gzip.Reader
	src  *bytes.Reader
	done bool
}

func (m *members) Read(p []byte) (int, error) {
	for !m.done {
		n, err := m.zr.Read(p)
		if err != io.EOF { // it comes unwrapped at the end of a member
			return n, err //nolint:wrapcheck // the caller names the file
		}
		m.done = m.zr.Reset(m.src) != nil
		m.zr.Multistream(false)
		if n > 0 {
			return n, nil
		}
	}
	return 0, io.EOF
}

// startsMarkup reports a head whose first character past a byte order mark
// and white space opens a tag, or that holds nothing else.
func startsMarkup(head []byte) bool {
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return len(head) == 0 || head[0] == '<'
}

// unknown converts data, of no format package imagefile tells: a metafile,
// compressed or not, or a compressed SVG file. It fails for anything else,
// naming what it can.
func (c *converter) unknown(ctx context.Context, data []byte, fonts *text.Fonts) error {
	if metafile.Format(data) != "" {
		return c.metafile(ctx, data, fonts)
	}
	expanded, err := c.compressed(ctx, data)
	if err != nil {
		return err
	}
	if expanded != nil {
		defer limits.BudgetFrom(ctx).Release(int64(len(expanded)))
		if metafile.Format(expanded) != "" {
			return c.metafile(ctx, expanded, fonts)
		}
		return c.svg(ctx, expanded, fonts)
	}
	if name := imagefile.Unsupported(data); name != "" {
		return convertError(fmt.Errorf("%w: the source is %s, which litho does not convert", imagefile.ErrUnsupported, name))
	}
	return fmt.Errorf("%w: the source is not an image of a format litho converts", office.ErrMalformed)
}
