package compliance

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// sharedProgramFonts returns two TrueType fonts, the objects 2 and 3 of the
// document, that embed the Ahem program, object 4, under
// encodings that send code 65 to different glyphs, and the program's bytes.
func sharedProgramFonts(t testing.TB, opts ...document.Option) (*document.Document, []ast.PdfDict, []byte) {
	t.Helper()
	ttf, err := os.ReadFile("../layout/testdata/Ahem.ttf")
	if err != nil {
		t.Fatalf("read the font: %v", err)
	}
	font := func(encoding string) string {
		return "<< /Type /Font /Subtype /TrueType /BaseFont /Ahem /FirstChar 65 /LastChar 65 /Widths [1000] /Encoding " + encoding +
			" /FontDescriptor << /Type /FontDescriptor /FontName /Ahem /Flags 32 /FontFile2 4 0 R >> >>"
	}
	data := cyclePDF(
		"<< /Type /Catalog >>",
		font("/WinAnsiEncoding"),
		font("<< /BaseEncoding /WinAnsiEncoding /Differences [65 /B] >>"),
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(ttf), ttf),
	)
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, opts...)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	var fonts []ast.PdfDict
	for num := 2; num <= 3; num++ {
		dict, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: num})
		if err != nil {
			t.Fatalf("resolve font %d: %v", num, err)
		}
		fonts = append(fonts, dict)
	}
	return doc, fonts, ttf
}

// TestFontProgram_TablesSharedAndUnwritten checks that two fonts embedding one
// program share it and its tables for the run, and that what one font's
// encoding sends a code to stays out of the table the other reads.
func TestFontProgram_TablesSharedAndUnwritten(t *testing.T) {
	t.Parallel()

	doc, fonts, ttf := sharedProgramFonts(t)
	ctx := withSharedPageContents(context.Background())
	want := typography.ExtractCharCodeToGID(ctx, ttf)
	if want['A'] == want['B'] || want['B'] == 0 {
		t.Fatalf("the font sends A and B to glyphs %d and %d, want two glyphs", want['A'], want['B'])
	}

	var programs []*fontProgram
	for i, font := range fonts {
		glyphs, ok := resolveSimpleFontGlyphs(ctx, doc, font)
		if !ok {
			t.Fatalf("font %d: no glyphs", i)
		}
		if gid, _ := glyphs.codeToGID.gid('A'); gid != want[uint16('A'+i)] {
			t.Errorf("font %d sends code 65 to glyph %d, want %d", i, gid, want[uint16('A'+i)])
		}
		programs = append(programs, embeddedFontProgram(ctx, doc, document.ResolveFontDescriptor(ctx, doc, font), "TrueType"))
	}
	if programs[0] != programs[1] {
		t.Error("two fonts of a run read two programs from one stream, want one")
	}
	if got := programs[0].charCodeToGID(ctx); !maps.Equal(got, want) {
		t.Errorf("the program maps %d codes after its fonts were resolved, want the %d it carries, unchanged", len(got), len(want))
	}
}

// TestRunFontPrograms_Bounded checks that a run lets go of its programs once
// their bytes and tables pass the font-program bound, and that a program it
// does not keep still answers.
func TestRunFontPrograms_Bounded(t *testing.T) {
	t.Parallel()

	_, _, ttf := sharedProgramFonts(t)
	for _, tc := range []struct {
		name   string
		budget int64
		kept   bool
	}{
		{"room for the bytes and the tables", 0, true},
		{"room for the bytes alone", 4 * (int64(len(ttf)) + fontProgramBytes + 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, fonts, _ := sharedProgramFonts(t, document.WithLimits(models.Limits{MaxStreamBytes: tc.budget}))
			ctx := withSharedPageContents(context.Background())
			set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
			for range 3 {
				glyphs, ok := resolveSimpleFontGlyphs(ctx, doc, fonts[0])
				if !ok || len(glyphs.widths) == 0 {
					t.Fatalf("resolveSimpleFontGlyphs = %d widths, %t", len(glyphs.widths), ok)
				}
				if bound := limits.MaxFontProgCacheBytes(doc.Limits()); set.fonts.held > bound {
					t.Fatalf("the run holds %d bytes of programs, want at most %d", set.fonts.held, bound)
				}
				if kept := set.fonts.byNum[4] != nil; kept != tc.kept {
					t.Errorf("the run keeps the program: %t, want %t", kept, tc.kept)
				}
			}
		})
	}
}

// TestFontProgram_ConcurrentReads runs the readers of one program at once, as
// the check groups do, for the race detector.
func TestFontProgram_ConcurrentReads(t *testing.T) {
	t.Parallel()

	doc, fonts, _ := sharedProgramFonts(t)
	ctx := withSharedPageContents(context.Background())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			font := fonts[i%len(fonts)]
			if _, ok := resolveSimpleFontGlyphs(ctx, doc, font); !ok {
				t.Error("resolveSimpleFontGlyphs: no glyphs")
			}
			program := embeddedFontProgram(ctx, doc, document.ResolveFontDescriptor(ctx, doc, font), "TrueType")
			if program.numGlyphs(ctx) == 0 || len(program.glyphNamed(ctx)) == 0 {
				t.Error("the program holds no named glyph")
			}
		})
	}
	wg.Wait()
}

// TestDecodeFontProgram_RunJudgesItsOwnBytes checks that a validation reads a
// damaged program the same whether or not rendering left what the filter
// recovered from it in the document's font-program cache: a program whose
// deflate data is corrupt embeds nothing, and one whose ASCII data is damaged
// counts as embedded, whatever the recovered bytes look like.
func TestDecodeFontProgram_RunJudgesItsOwnBytes(t *testing.T) {
	t.Parallel()

	ttf, err := os.ReadFile("testdata/cidfont_notdef_min.ttf")
	if err != nil {
		t.Fatalf("read the font: %v", err)
	}
	var deflated bytes.Buffer
	zw := zlib.NewWriter(&deflated)
	if _, err := zw.Write(ttf); err != nil {
		t.Fatalf("deflate: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("deflate: %v", err)
	}
	corrupt := deflated.Bytes()
	corrupt[len(corrupt)-1] ^= 0x55 // the Adler-32 check

	const programNum = 8
	for _, tc := range []struct {
		name, filter string
		program      []byte
		recovered    []byte
	}{
		{"corrupt deflate data", "FlateDecode", corrupt, ttf},
		{"damaged ASCII data", "ASCIIHexDecode", []byte("007F0000!>"), []byte{0, 0x7F, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			violations := func(rendered bool) []string {
				t.Helper()
				const content = "BT /F1 12 Tf 10 50 Td <0001> Tj ET"
				doc := cycleDoc(t,
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
					exponentStream("", content),
					"<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+Test /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
					"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /ABCDEF+Test /CIDToGIDMap /Identity"+
						" /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R >>",
					"<< /Type /FontDescriptor /FontName /ABCDEF+Test /Flags 4 /FontBBox [0 0 1000 1000] /ItalicAngle 0"+
						" /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 8 0 R >>",
					exponentStream("/Filter /"+tc.filter, string(tc.program)),
				)
				if rendered {
					doc.SetCachedFontProgram(programNum, tc.recovered)
				}
				found, err := ValidatePDFA(context.Background(), doc, models.PDFA2b)
				if err != nil {
					t.Fatalf("ValidatePDFA: %v", err)
				}
				var out []string
				for _, v := range found {
					out = append(out, v.Error())
				}
				return out
			}
			if got, want := violations(true), violations(false); !slices.Equal(got, want) {
				t.Errorf("violations once the program is cached as rendering recovers it = %q, want %q", got, want)
			}
		})
	}
}
