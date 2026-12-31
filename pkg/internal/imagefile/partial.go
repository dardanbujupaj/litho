package imagefile

import (
	"context"
	"fmt"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// PartialPictures gathers the warnings of the pictures of one conversion that
// are drawn in part, since the data of their files is damaged or ends early.
// The readers of this package report to the one their context carries
// ([WithPartialPictures]), whichever converter calls them, and the caller of
// the converter takes the warnings once the file is written: a header or a
// footer may read a picture as late as that. A picture is reported once,
// however often it is read. The format reported is that of the damaged data.
// A picture none of whose data can be drawn is no concern of it: its reader
// fails, and the converter leaves the picture out.
//
// Of a JPEG file written as it is, only data that ends early is found
// ([dct.EndsEarly]): damage ahead of its end would take decoding it.
//
// It is safe for concurrent use.
type PartialPictures struct {
	mu       sync.Mutex
	seen     map[string]bool
	warnings []typeset.Warning
}

// Warnings returns the warnings gathered so far, in the order the pictures
// were read.
func (p *PartialPictures) Warnings() []typeset.Warning {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.warnings[:len(p.warnings):len(p.warnings)]
}

// partialKey addresses the [PartialPictures] a context carries, and labelKey
// the name of the picture being read.
type (
	partialKey struct{}
	labelKey   struct{}
)

// WithPartialPictures returns a context that carries a new PartialPictures,
// and it.
func WithPartialPictures(ctx context.Context) (context.Context, *PartialPictures) {
	p := &PartialPictures{seen: map[string]bool{}}
	return context.WithValue(ctx, partialKey{}, p), p
}

// Labelled returns a context for reading one picture, which a warning names
// label, such as "picture word/media/image1.jpeg". A picture read without one
// is "a picture".
func Labelled(ctx context.Context, label string) context.Context {
	return context.WithValue(ctx, labelKey{}, label)
}

// drawnInPart reports that part of the picture being read is lost with its data
// in format f, damaged or ending early.
func drawnInPart(ctx context.Context, f Format) {
	p, ok := ctx.Value(partialKey{}).(*PartialPictures)
	if !ok {
		return
	}
	label, ok := ctx.Value(labelKey{}).(string)
	if !ok {
		label = "a picture"
	}
	msg := fmt.Sprintf("%s is drawn in part: its %s data is damaged or ends early", label, f)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen[msg] {
		return
	}
	p.seen[msg] = true
	p.warnings = append(p.warnings, typeset.Warning{Code: warn.PictureUnreadable, Effect: warn.Omitted, Message: msg})
}

// JPEGImage returns the JPEG file data as [typeset.JPEGImage] keeps it, and
// fails as it does. A file whose data ends before its picture is reported as
// drawn in part ([PartialPictures]).
func JPEGImage(ctx context.Context, data []byte) (*typeset.ImageSource, error) {
	src, err := typeset.JPEGImage(ctx, data)
	if err != nil {
		return nil, err
	}
	if err := checkJPEGEnd(ctx, data); err != nil {
		return nil, err
	}
	return src, nil
}

// checkJPEGEnd reports the JPEG file data, written as it is, as drawn in part
// when it ends before its picture. It reads nothing under a context that
// carries no [PartialPictures], and fails with the context's error alone.
func checkJPEGEnd(ctx context.Context, data []byte) error {
	if ctx.Value(partialKey{}) == nil {
		return nil
	}
	early, err := dct.EndsEarly(ctx, data)
	if err != nil {
		return fmt.Errorf("reading the end of the JPEG picture: %w", err)
	}
	if early {
		drawnInPart(ctx, JPEG)
	}
	return nil
}
