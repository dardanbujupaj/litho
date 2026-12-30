package office

import (
	"bytes"
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// This file holds the set of font programs a document embeds in itself,
// which every converter that reads embedded fonts loads alike. How a
// format stores a program (an obfuscated or Embedded OpenType part, a
// font declaration) is its reader's; the set of faces, their charge and the
// refusal of a program whose licence forbids embedding are format-neutral
// and live here, in the package every Office and OpenDocument converter
// imports, which no package reader needs and none imports.

// Font weights of an embedded face (ISO/IEC 14496-22, OS/2 table,
// usWeightClass): the regular and the bold face.
const (
	weightRegular = 400
	weightBold    = 700
)

// EmbeddedFonts gathers the faces a document embeds in itself, for one
// conversion. The zero value is empty and ready to use. It is not safe for
// concurrent use.
type EmbeddedFonts struct {
	faces []*text.Face
}

// Load parses program, an sfnt font program, into a face of family in the
// style bold and italic name. The face joins the set only when it loads. The
// faces of a set have no cap of their own: each stays in memory for the whole
// conversion, whose memory budget its program and its tables are charged to.
//
// It returns an error the conversion stops on (see limits.Stops) when
// ctx ends or the program passes the conversion's memory budget. Any other
// error is for the caller to warn of and go on: a program that does not
// parse, or, wrapping [ErrFontRestricted], a program or a collection
// with a face whose licence forbids embedding it. Load keeps program and the caller must not modify
// it.
func (e *EmbeddedFonts) Load(ctx context.Context, program []byte, family string, bold, italic bool) error {
	d := text.FaceDescriptor{Family: family, WeightMin: weightRegular, WeightMax: weightRegular}
	if bold {
		d.WeightMin, d.WeightMax = weightBold, weightBold
	}
	if italic {
		d.Style = text.FaceItalic
	}
	// litho embeds the program in the PDF it writes: a font whose licence
	// forbids embedding is not used (OpenType, OS/2 table, fsType; the EOT
	// format, 2.3, asks the same of a reader of embedded fonts).
	if err := embeddable(program); err != nil {
		return err
	}
	mem := limits.BudgetFrom(ctx)
	if err := mem.ChargeUnits(int64(len(program)), 1, "font programs"); err != nil {
		return err
	}
	fc, err := text.LoadFace(ctx, program, d)
	if err != nil {
		mem.Release(int64(len(program)))
		return err
	}
	e.faces = append(e.faces, fc)
	return nil
}

// embeddable returns an error wrapping [ErrFontRestricted] when the licence
// of the face of program forbids embedding it, or that of one face of a
// collection. A program or a face that does not read is for its loader to
// refuse.
func embeddable(program []byte) error {
	r, size := bytes.NewReader(program), int64(len(program))
	faces, err := truetype.Faces(r, size)
	if err != nil {
		return nil //nolint:nilerr // the loader names what does not parse
	}
	for _, dir := range faces {
		if info, err := truetype.ReadInfoAt(r, size, dir); err == nil && info.EmbeddingRestricted() {
			return fmt.Errorf("%w: fsType 0x%04X", ErrFontRestricted, info.FSType)
		}
	}
	return nil
}

// Apply returns fonts with the loaded faces ahead of its own, for the
// conversion (see [text.Fonts.WithFaces]): a family the document embeds
// draws with its embedded faces, and a character they lack falls to the
// next family of the run's list. fonts is not modified; with no face
// loaded, Apply returns fonts itself.
func (e *EmbeddedFonts) Apply(fonts *text.Fonts) *text.Fonts {
	if fonts == nil || len(e.faces) == 0 {
		return fonts
	}
	return fonts.WithFaces(text.NewFaceSet(e.faces))
}
