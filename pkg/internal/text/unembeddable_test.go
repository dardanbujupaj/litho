package text

import (
	"context"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// omega is the character the damaged faces of these tests cover and the
// text's own font does not.
const omega = 'Ω'

// layoutTable returns a GSUB or GPOS table of one script, DFLT, whose
// default language system lists features, and of one liga feature that
// lists lookups, over an empty lookup list.
func layoutTable(features, lookups []uint16) []byte {
	be := binary.BigEndian
	b := []byte{0, 1, 0, 0} // version 1.0
	b = be.AppendUint16(b, 10)
	featureList := 10 + 12 + 6 + 2*len(features)
	b = be.AppendUint16(b, uint16(featureList))
	b = be.AppendUint16(b, uint16(featureList+12+2*len(lookups)))
	b = append(be.AppendUint16(b, 1), "DFLT"...)
	b = be.AppendUint16(b, 8)      // the script, from the list
	b = be.AppendUint16(b, 4)      // its default language system
	b = be.AppendUint16(b, 0)      // no other
	b = be.AppendUint16(b, 0)      // lookupOrder
	b = be.AppendUint16(b, 0xFFFF) // no required feature
	b = be.AppendUint16(b, uint16(len(features)))
	for _, f := range features {
		b = be.AppendUint16(b, f)
	}
	b = append(be.AppendUint16(b, 1), "liga"...)
	b = be.AppendUint16(b, 8) // the feature, from the list
	b = be.AppendUint16(b, 0) // no parameters
	b = be.AppendUint16(b, uint16(len(lookups)))
	for _, l := range lookups {
		b = be.AppendUint16(b, l)
	}
	return be.AppendUint16(b, 0) // no lookup
}

// overlappingCmap returns a cmap table of one format 12 subtable of n
// groups, each mapping every character from U+0001 up to glyph 1 and on.
func overlappingCmap(n int) []byte {
	be := binary.BigEndian
	b := []byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12, 0, 12, 0, 0}
	b = be.AppendUint32(b, uint32(16+12*n))
	b = be.AppendUint32(b, 0)
	b = be.AppendUint32(b, uint32(n))
	for range n {
		b = be.AppendUint32(b, 1)
		b = be.AppendUint32(b, 0x10FFFF)
		b = be.AppendUint32(b, 1)
	}
	return b
}

// TestCheckCmapCodes locks the cap on the characters a cmap subtable maps:
// once over Unicode passes, twice does not, in formats 4 and 12.
func TestCheckCmapCodes(t *testing.T) {
	t.Parallel()
	format4 := func(n int) []byte {
		b := make([]byte, 16+8*n)
		binary.BigEndian.PutUint16(b, 4)
		binary.BigEndian.PutUint16(b[6:], uint16(2*n))
		for i := range n {
			binary.BigEndian.PutUint16(b[14+2*i:], 0xFFFF)
		}
		return b
	}
	for _, tt := range []struct {
		name string
		sub  []byte
		ok   bool
	}{
		{"format 12, Unicode once", overlappingCmap(1)[12:], true},
		{"format 12, past the cap", overlappingCmap(2)[12:], false},
		{"format 4, at the cap", format4(maxCmapCodes >> 16), true},
		{"format 4, past the cap", format4(maxCmapCodes>>16 + 1), false},
		{"format 12, cut short", overlappingCmap(2)[12:20], true},
	} {
		if err := checkCmapCodes(tt.sub); (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// TestLayout_PassesOverFacesThatDoNotEmbed locks that a character takes
// the next face that covers it when the first does not embed, that it
// draws the missing glyph when no other does, and that a family of such a
// face is as if it were not installed.
func TestLayout_PassesOverFacesThatDoNotEmbed(t *testing.T) {
	t.Parallel()
	whole := familyFace("Broken", "Regular", 400, false, omega)
	gdef := make([]byte, 18)
	copy(gdef, []byte{0, 1, 0, 3})
	binary.BigEndian.PutUint32(gdef[14:], 1<<30)
	marks := make([]byte, 14)
	copy(marks, []byte{0, 1, 0, 2})
	binary.BigEndian.PutUint16(marks[12:], 0xFFFF)
	maxp := slices.Clone(sfntTable(t, whole, "maxp"))
	binary.BigEndian.PutUint16(maxp[4:], 4) // .notdef, space, A and B
	hhea := slices.Clone(sfntTable(t, whole, "hhea"))
	binary.BigEndian.PutUint16(hhea[34:], 4)
	tests := []struct {
		name string
		data []byte
	}{
		{"cmap ranges past the cap", fontbuild.WithTable(whole, "cmap", overlappingCmap(3))},
		{"cmap of format 13", fontbuild.WithTable(whole, "cmap", fontbuild.ManyToOneCmap(0, 0x10FFFF, 1))},
		{"no hmtx", fontbuild.WithTable(whole, "hmtx", nil)},
		{"hmtx cut short", fontbuild.WithTable(whole, "hmtx", make([]byte, 6))},
		{"no hhea", fontbuild.WithTable(whole, "hhea", nil)},
		{"GDEF variation store past the table", fontbuild.WithTable(whole, "GDEF", gdef)},
		{"GDEF mark sets past the table", fontbuild.WithTable(whole, "GDEF", marks)},
		{"a cmap glyph past the last one", fontbuild.WithTable(fontbuild.WithTable(whole, "maxp", maxp), "hhea", hhea)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sans := fontFile{name: "a_sans.ttf", data: familyFace("Test Sans", "Regular", 400, false)}
			broken := fontFile{name: "b_broken.ttf", data: tt.data}
			next := fontFile{name: "c_next.ttf", data: familyFace("Next", "Regular", 400, false, omega)}

			if got := drawnBy(t, newTestFonts(t, sans, broken, next), "A"+string(omega), style()); !strings.Contains(got, "c_next") {
				t.Errorf("Ω drawn with %s, want the next face that covers it", got)
			}
			f := newTestFonts(t, sans, broken)
			_, rep := layout(t, f, "A"+string(omega), style(), 1000, Collapse)
			if string(rep.MissingGlyphs) != string(omega) {
				t.Errorf("missing glyphs %q, want Ω", string(rep.MissingGlyphs))
			}
			s := style()
			s.Families = []string{"Broken", "Test Sans"}
			if tt.name == "a cmap glyph past the last one" {
				return // the face draws the characters it has glyphs for
			}
			if got := drawnBy(t, f, "AB", s); !strings.Contains(got, "a_sans") {
				t.Errorf("a family that does not embed draws with %s, want the next family", got)
			}
			if _, err := LoadFace(context.Background(), tt.data, FaceDescriptor{Family: "X"}); err == nil {
				t.Error("LoadFace took the font for a document face")
			}
		})
	}
}

// TestLayout_IgnoresUnknownFeaturesAndLookups locks that a face whose
// layout tables name features and lookups they do not hold still draws,
// without them.
func TestLayout_IgnoresUnknownFeaturesAndLookups(t *testing.T) {
	t.Parallel()
	whole := familyFace("Broken", "Regular", 400, false, omega)
	for _, tag := range []string{"GSUB", "GPOS"} {
		for name, table := range map[string][]byte{
			"lookup":  layoutTable([]uint16{0}, []uint16{0xFF00}),
			"feature": layoutTable([]uint16{0, 0x7FFF}, nil),
		} {
			f := newTestFonts(t,
				fontFile{name: "a_sans.ttf", data: familyFace("Test Sans", "Regular", 400, false)},
				fontFile{name: "b_broken.ttf", data: fontbuild.WithTable(whole, tag, table)},
			)
			if got := drawnBy(t, f, "A"+string(omega), style()); !strings.Contains(got, "b_broken") {
				t.Errorf("%s with an unknown %s: Ω drawn with %s, want the only face that covers it", tag, name, got)
			}
		}
	}
}

// TestLayout_GlyphPastTheLastOne locks that a glyph the font does not hold,
// from its cmap or from a substitution, is the missing glyph: the PDF
// writer has no width for it.
func TestLayout_GlyphPastTheLastOne(t *testing.T) {
	t.Parallel()
	whole := familyFace("Broken", "Regular", 400, false, omega)
	maxp := slices.Clone(sfntTable(t, whole, "maxp"))
	binary.BigEndian.PutUint16(maxp[4:], 4)
	hhea := slices.Clone(sfntTable(t, whole, "hhea"))
	binary.BigEndian.PutUint16(hhea[34:], 4)
	// The liga feature substitutes A, glyph 2, by glyph 2+1000.
	gsub := layoutTable([]uint16{0}, []uint16{0})
	gsub = append(gsub[:len(gsub)-2], 0, 1, 0, 4, // one lookup
		0, 1, 0, 0, 0, 1, 0, 8, // single substitution of one subtable
		0, 1, 0, 6, 0x03, 0xE8, // format 1, delta 1000
		0, 1, 0, 1, 0, 2) // coverage of glyph 2
	for _, tt := range []struct {
		name string
		data []byte
		text string
	}{
		{"cmap", fontbuild.WithTable(fontbuild.WithTable(whole, "maxp", maxp), "hhea", hhea), "B" + string(omega)},
		{"substitution", fontbuild.WithTable(whole, "GSUB", gsub), "BA"},
	} {
		f := newTestFonts(t, fontFile{name: "broken.ttf", data: tt.data})
		lines, _ := layout(t, f, tt.text, style(), 1000, Collapse)
		for _, r := range lines[0].Runs {
			for _, g := range r.Glyphs {
				if g.GID > 4 {
					t.Errorf("%s: glyph %d of a font of 5 at most", tt.name, g.GID)
				}
			}
		}
		if runs := lines[0].Runs; runs[len(runs)-1].Glyphs[len(runs[len(runs)-1].Glyphs)-1].GID != 0 {
			t.Errorf("%s: the last glyph is not the missing glyph", tt.name)
		}
	}
}
