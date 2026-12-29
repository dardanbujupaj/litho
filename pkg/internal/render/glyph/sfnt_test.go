package glyph

import (
	"context"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// format12Cmap returns a cmap table that declares every encoding of encodings,
// a platform and an encoding ID each, over one format 12 subtable of groups:
// a first code, a last one and the glyph of the first.
func format12Cmap(encodings [][2]uint16, groups [][3]uint32) []byte {
	b := binary.BigEndian
	out := b.AppendUint16([]byte{0, 0}, uint16(len(encodings))) //nolint:gosec // a test declares fewer than 65536.
	for _, e := range encodings {
		out = b.AppendUint16(out, e[0])
		out = b.AppendUint16(out, e[1])
		out = b.AppendUint32(out, uint32(4+8*len(encodings))) //nolint:gosec // as above.
	}
	out = append(out, 0, 12, 0, 0)
	for _, v := range []int{16 + 12*len(groups), 0, len(groups)} {
		out = b.AppendUint32(out, uint32(v)) //nolint:gosec // a test table is small.
	}
	for _, g := range groups {
		for _, v := range g {
			out = b.AppendUint32(out, v)
		}
	}
	return out
}

// embedTrueType returns a nonsymbolic TrueType font over a program whose cmap
// table is cmap.
func embedTrueType(cmap []byte) ast.PdfDict {
	program := fontbuild.TrueType{PostScriptName: "T", Family: "T", Subfamily: "Regular", Glyphs: glyphs}.Build()
	return simpleFont("TrueType", descriptor(32, "FontFile2", fontbuild.WithTable(program, "cmap", cmap), ast.PdfDict{}), ast.PdfName("WinAnsiEncoding"), 500)
}

// countingContext counts the checks of its Err.
type countingContext struct {
	context.Context
	checks int
}

func (c *countingContext) Err() error {
	c.checks++
	return c.Context.Err()
}

// TestCmapOfManyRecordsIsReadAFewTimes loads a font whose cmap declares
// thousands of subtables that map no code. Reading each one, over a scan of
// all the records, grew as the square of the table.
func TestCmapOfManyRecordsIsReadAFewTimes(t *testing.T) {
	t.Parallel()
	encodings := make([][2]uint16, 3000)
	for i := range encodings {
		encodings[i] = [2]uint16{0, uint16(i)} //nolint:gosec // below 3000.
	}
	ctx := &countingContext{Context: context.Background()}
	if _, err := Load(ctx, testDoc(), embedTrueType(format12Cmap(encodings, [][3]uint32{{'A', 'A', 0}})), Options{}); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ctx.checks > 1000 {
		t.Errorf("loading the font checked its context %d times, want a number the records do not raise", ctx.checks)
	}
}

// TestSimpleFontKeepsTheCodesItCanShow loads a font of a few hundred bytes
// whose cmap maps every Unicode character: the font keeps what 256 codes can
// look up, and still draws them.
func TestSimpleFontKeepsTheCodesItCanShow(t *testing.T) {
	t.Parallel()
	groups := [][3]uint32{{'B', 'B', 2}, {'A', 'A', 1}}
	for c := uint32(0x100); c < 0x110000; c += 0xFF00 {
		groups = append(groups, [3]uint32{c, c + 0xFEFF, 1})
	}
	f := load(t, embedTrueType(format12Cmap([][2]uint16{{3, 1}, {3, 0}, {1, 0}}, groups)), Options{})
	tables := f.prog.sfnt()
	if n := len(tables.unicode) + len(tables.symbol) + len(tables.mac); n > 2000 {
		t.Errorf("the font keeps %d cmap entries", n)
	}
	if a, b := glyphOf(t, f, 'A'), glyphOf(t, f, 'B'); a.Notdef || b.Notdef || width(t, a) >= width(t, b) {
		t.Errorf("A and B draw %v and %v, want the glyphs 600 and 700 wide", a.Outline, b.Outline)
	}
}

// TestPostNamesConcurrentUse draws a glyph only the post table names from
// several goroutines, the first of which reads the table.
func TestPostNamesConcurrentUse(t *testing.T) {
	t.Parallel()
	f := load(t, embedTrueType(format12Cmap([][2]uint16{{3, 1}}, [][3]uint32{{'A', 'A', 1}})), Options{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			g, err := f.Glyph(context.Background(), Code{Bytes: []byte{'B'}, Value: 'B'})
			if err != nil || g.Notdef || g.Outline.Empty() {
				t.Errorf("B draws %v, %v; want the glyph the post table names", g, err)
			}
		})
	}
	wg.Wait()
}

// TestCmapOfAnUndefinedUnicodeEncoding draws through a cmap whose only record
// is of the Unicode platform, under an encoding ID the format does not define.
func TestCmapOfAnUndefinedUnicodeEncoding(t *testing.T) {
	t.Parallel()
	// The post table names the glyphs, so A maps to the glyph of B to tell the
	// cmap from it.
	f := load(t, embedTrueType(format12Cmap([][2]uint16{{0, 7}}, [][3]uint32{{'A', 'A', 2}})), Options{})
	if a, b := glyphOf(t, f, 'A'), glyphOf(t, f, 'B'); a.Notdef || width(t, a) != width(t, b) {
		t.Errorf("A draws %v, want the glyph of B, %v", a.Outline, b.Outline)
	}
}
