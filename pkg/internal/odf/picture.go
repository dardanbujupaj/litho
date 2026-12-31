package odf

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ErrExternalPicture reports a picture or a font linked outside the
// package, which a converter does not fetch.
var ErrExternalPicture = errors.New("odf: the picture is linked outside the package")

// PictureBytes returns the bytes of the picture a draw:image holds (ODF
// 1.3, Part 3, 10.4.4): the package entry its xlink:href names, else its
// office:binary-data child in base64 (10.4.5), which a flat document uses.
// It fails with [ErrExternalPicture] for an href that holds "://" or is a
// data: URI, an error [IsNotExist] reports for an entry the package does
// not hold, the errors of [Package.ReadFile], and office.ErrMalformed for
// base64 that does not decode or a draw:image with neither.
func (p *Package) PictureBytes(ctx context.Context, img *Element) ([]byte, error) {
	return p.embeddedBytes(ctx, img, "picture")
}

// PictureLabel names a picture in a message: "picture " and the entry
// href names, or "an embedded picture" for one held as base64 data.
func PictureLabel(href string) string {
	if href == "" {
		return "an embedded picture"
	}
	return "picture " + warn.Shown(href)
}

// FontBytes returns the font program an svg:font-face-uri embeds (ODF
// 1.3, Part 3, 16.23): the package entry its xlink:href names, else its
// office:binary-data child in base64, which a flat document uses. It
// fails as [Package.PictureBytes] does.
func (p *Package) FontBytes(ctx context.Context, uri *Element) ([]byte, error) {
	return p.embeddedBytes(ctx, uri, "font")
}

// embeddedBytes returns the bytes el holds, a picture or a font, what,
// by its xlink:href or its office:binary-data child.
func (p *Package) embeddedBytes(ctx context.Context, el *Element, what string) ([]byte, error) {
	if href := el.A(NSXLink, "href"); href != "" {
		if strings.Contains(href, "://") || strings.HasPrefix(href, "data:") {
			return nil, ErrExternalPicture
		}
		if p.Flat {
			return nil, fmt.Errorf("%w: %s", errNoEntry, warn.Shown(href))
		}
		return p.ReadFile(ctx, href)
	}
	bin := el.Child(NSOffice, "binary-data")
	if bin == nil {
		return nil, fmt.Errorf("%w: a %s with neither an href nor binary data", office.ErrMalformed, what)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(bin.TextContent()), ""))
	if err != nil {
		return nil, fmt.Errorf("%w: a %s's binary data does not decode: %w", office.ErrMalformed, what, err)
	}
	return data, nil
}

// UndrawnFormat names the raster formats LibreOffice keeps in a document
// and prints as its broken-picture placeholder, which the converters
// leave out with a warning naming the format: "ICO" (the Windows icon
// directory) and "JPEG 2000", told by their signatures; "" for any other.
func UndrawnFormat(data []byte) string {
	switch imagefile.Sniff(data) {
	case imagefile.ICO:
		return "ICO"
	case imagefile.JPEG2000:
		return "JPEG 2000"
	case imagefile.Unknown, imagefile.PNG, imagefile.JPEG, imagefile.GIF, imagefile.WebP, imagefile.BMP, imagefile.TIFF, imagefile.SVG:
	}
	return ""
}

// IsStarView reports whether data is a StarView metafile by its signature,
// which litho does not draw. Package metafile draws the Windows metafiles,
// EMF and WMF.
func IsStarView(data []byte) bool {
	return bytes.HasPrefix(data, []byte("VCLMTF"))
}

// ReducedPicture reads the picture data reduced into pic
// ([imagefile.ReducedPicture]): one past the pixel cap, which tooLarge
// reports, or else one the memory budget cannot hold decoded. It returns
// pic, reported, or nil when the picture does not decode, reported, or when
// stop says the error ends the conversion; done is false only for a picture
// the budget cannot hold that cannot be read reduced, which the caller
// decodes as before, so that the budget refuses it. report takes the
// construct a warning is given once for, its code, its effect and its
// message.
func ReducedPicture(ctx context.Context, pic *layout.Picture, data []byte, tooLarge error, report func(construct string, code warn.Code, effect warn.Effect, msg string), stop func(error) bool) (_ *layout.Picture, done bool) {
	src, note, err := imagefile.ReducedPicture(ctx, data, tooLarge != nil)
	switch {
	case err == nil:
		pic.Source = src
		report("picture-reduced", warn.LimitReached, warn.Approximated, note)
		return pic, true
	case stop(err):
	case tooLarge == nil && errors.Is(err, imagefile.ErrUnreducible):
		return nil, false
	default:
		report("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture does not decode: %v", err))
	}
	return nil, true
}

// IsPDF reports whether data is a PDF file by its header (ISO 32000-1,
// 7.5.2): LibreOffice stores a PDF a document embeds as a picture as the
// file itself, a draw:image beside its bitmap replacement.
func IsPDF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("%PDF-"))
}

// MediaType returns the manifest's media type of the entry or directory
// name, "" when the manifest does not list it (ODF 1.3, Part 2, 4.3): an
// embedded object's directory, "Object 1/", is listed with its document's
// media type, application/vnd.oasis.opendocument.chart for a chart.
func (p *Package) MediaType(name string) string {
	return p.mediaTypes[cleanName(name)]
}

// MimeChart is the media type of an OpenDocument chart (ODF 1.3, Part 3,
// Appendix C).
const MimeChart = "application/vnd.oasis.opendocument.chart"
