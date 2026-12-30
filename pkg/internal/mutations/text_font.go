package mutations

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
)

// TextFontCandidate is one font program a [TextFontSource] offers.
type TextFontCandidate struct {
	// Key identifies the program among all the ones offered while a document is
	// edited, so that it is read once: two candidates with one comparable Key
	// read the same program. Nil reads the program at every line that tries it.
	Key any
	// Program reads the program. No bytes and no error stand for a program to
	// pass over.
	Program func(ctx context.Context) ([]byte, error)
}

// TextFontRequest describes the font a line of text asks for.
type TextFontRequest struct {
	// StandardFont is the standard 14 font the text was asked in, such as
	// Helvetica-Bold, which a source matches by family and style; "" stands
	// for Helvetica.
	StandardFont string
	// Text is the line to draw. Every character of it has to have a glyph in
	// the program that draws it.
	Text string
}

// TextFontSource offers the programs that may draw a line of text, best
// first: TrueType programs, or OpenType programs with CFF outlines. A program
// that does not cover every character of the text gives way to the next one.
// A source shared by concurrent edits must be safe for concurrent use.
type TextFontSource func(ctx context.Context, req TextFontRequest) ([]TextFontCandidate, error)

// maxTextFontCandidates bounds the programs one line of text tries. Anti-DoS
// guard, not spec-mandated: a system ships a few hundred font files, and a
// line's coverage is settled by the first one that has its glyphs.
const maxTextFontCandidates = 4096

// maxUncoveredListed bounds how many characters a refusal names.
const maxUncoveredListed = 8

// textFonts draws the lines of text of one edit with the fonts of a
// [fontStore]. A line asks [textFonts.draw] for its font, which records the
// glyphs the line uses, so two lines drawn with the same program share one
// embedded subset, whichever edit of the store drew them.
type textFonts struct {
	store  *fontStore
	source TextFontSource
	// fonts are the fonts the lines of this edit draw with, in the order they
	// were taken. A line takes one of them before it asks the source, so what
	// an edit draws with does not depend on the edits before it.
	fonts []*sharedTextFont
	// fontMetrics caches the /DR fonts read for their widths, by object
	// number ([textFonts.metrics]).
	fontMetrics map[int]*typography.Font
}

// fontStore holds the fonts the edits of one [EditRun] draw with. Each
// program is parsed once and written once, subset to the glyphs every edit
// drew.
type fontStore struct {
	// loaded holds the programs parsed, by the hash of their bytes, and read
	// those a candidate with a key gave, by that key, nil for one that gave
	// none that parses.
	loaded map[[32]byte]*embed.Font
	read   map[any]*embed.Font
	// fonts are the embedded fonts, in the order they were first drawn with.
	fonts []*sharedTextFont
	// standard are the standard 14 fonts written, by name.
	standard map[string]ast.PdfIndirectRef
}

// metrics returns the font dict, reached as obj, read for its widths as text
// extraction reads them, or nil when it does not read. An indirect font is
// read once an edit.
func (f *textFonts) metrics(ctx context.Context, doc *document.Document, obj ast.PdfObject, dict ast.PdfDict) *typography.Font {
	ref, indirect := obj.(ast.PdfIndirectRef)
	if indirect {
		if font, ok := f.fontMetrics[ref.ObjectNum]; ok {
			return font
		}
	}
	font, err := typography.ResolveFont(ctx, doc, dict)
	if err != nil {
		doc.Logger.Debug("reading a form font for its widths", slog.Any("err", err))
		font = nil
	}
	if indirect {
		if f.fontMetrics == nil {
			f.fontMetrics = make(map[int]*typography.Font)
		}
		f.fontMetrics[ref.ObjectNum] = font
	}
	return font
}

// zapfDingbats returns the standard ZapfDingbats a check mark falls back on
// ([checkMarkAppearance]), see [fontStore.standardFont].
func (f *textFonts) zapfDingbats(alloc *writer.ObjAllocator) (ast.PdfIndirectRef, error) {
	ref, err := f.store.standardFont(alloc, "ZapfDingbats")
	if err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("writing the check mark font: %w", err)
	}
	return ref, nil
}

// standardFont returns the standard Helvetica the edit's appearances fall
// back on ([appearanceFont]), see [fontStore.standardFont].
func (f *textFonts) standardFont(alloc *writer.ObjAllocator) (ast.PdfIndirectRef, error) {
	ref, err := f.store.standardFont(alloc, "Helvetica")
	if err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("writing the fallback font: %w", err)
	}
	return ref, nil
}

// standardFont returns the standard 14 font name, writing it at the first
// call for it ([typography.WriteStandard14Font]).
func (t *fontStore) standardFont(alloc *writer.ObjAllocator, name string) (ast.PdfIndirectRef, error) {
	if ref, ok := t.standard[name]; ok {
		return ref, nil
	}
	ref, err := typography.WriteStandard14Font(alloc, name)
	if err != nil {
		return ast.PdfIndirectRef{}, err
	}
	if t.standard == nil {
		t.standard = make(map[string]ast.PdfIndirectRef)
	}
	t.standard[name] = ref
	return ref, nil
}

// sharedTextFont is one program the edits draw with: the font object it
// is reached by and the subset recording the glyphs their lines draw (see
// [embed.Subset]).
type sharedTextFont struct {
	font *embed.Font
	sub  *embed.Subset
	ref  ast.PdfIndirectRef
	// identity is set for a font whose codes are glyph IDs
	// ([embed.Font.NewIdentitySubset]).
	identity bool
	// placed is set once the font's objects have their numbers, and stale
	// while it was drawn with since it was last written.
	placed, stale bool
}

// encode records the glyphs text draws and returns text as a hex string of
// the codes that select them. Each glyph is recorded with the character it
// is drawn for, which its ToUnicode entry names: a glyph two characters
// share, as a CJK ideograph and its Kangxi radical do, extracts as the one
// the text held, not as the first the program's cmap lists. A character the
// program lacks draws .notdef and names nothing.
func (s *sharedTextFont) encode(text string) string {
	s.stale = true
	var b strings.Builder
	b.WriteString("<")
	for _, r := range text {
		gid, ok := s.font.GID(r)
		chars := string(r)
		if !ok {
			gid, chars = 0, ""
		}
		fmt.Fprintf(&b, "%04X", s.sub.Code(gid, chars))
	}
	b.WriteString(">")
	return b.String()
}

// newTextFonts returns the fonts of one edit that shares none, offered by
// source, which may be nil: every line then fails with [ErrNoFontCovers].
func newTextFonts(source TextFontSource) *textFonts {
	return new(fontStore).forEdit(source)
}

// forEdit is [newTextFonts] for an edit that shares the fonts of the store.
func (t *fontStore) forEdit(source TextFontSource) *textFonts {
	return &textFonts{store: t, source: source}
}

// drawnText is what a line of text draws with: the font object, the name it
// is reached by in a resource dictionary, and the text encoded for it.
type drawnText struct {
	ref     ast.PdfIndirectRef
	resName string
	encoded string
	// font is the program that draws the text, which a placed stamp measures.
	font *embed.Font
}

// draw returns the font that draws req's text: a font of an earlier line of the
// edit when its program covers the text, else the first program the source
// offers that does. It fails with [ErrNoFontCovers], naming the characters no
// program has, when none does.
func (t *textFonts) draw(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, req TextFontRequest) (drawnText, error) {
	for _, s := range t.fonts {
		if len(s.font.Uncovered(req.Text)) == 0 {
			return t.use(s, req.Text), nil
		}
	}
	var candidates []TextFontCandidate
	if t.source != nil {
		var err error
		candidates, err = t.source(ctx, req)
		if err != nil {
			return drawnText{}, fmt.Errorf("offering fonts for the text: %w", err)
		}
	}
	if len(candidates) > maxTextFontCandidates {
		candidates = candidates[:maxTextFontCandidates]
	}
	uncovered := distinctRunes(req.Text)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return drawnText{}, err
		}
		font, err := t.store.program(ctx, doc, candidate)
		if err != nil {
			return drawnText{}, fmt.Errorf("reading a font program: %w", err)
		}
		if font == nil {
			continue
		}
		missing := font.Uncovered(req.Text)
		if len(missing) == 0 {
			s := t.store.shared(alloc, font, false)
			t.fonts = append(t.fonts, s)
			return t.use(s, req.Text), nil
		}
		if len(missing) < len(uncovered) {
			uncovered = missing
		}
	}
	return drawnText{}, fmt.Errorf("%w: %s", ErrNoFontCovers, describeRunes(uncovered))
}

// use records the glyphs text draws with s and returns the drawing.
func (t *textFonts) use(s *sharedTextFont, text string) drawnText {
	return drawnText{
		ref:     s.ref,
		resName: fmt.Sprintf("TextF%d", s.ref.ObjectNum),
		encoded: s.encode(text),
		font:    s.font,
	}
}

// program returns the program candidate reads, parsed, or nil for one to
// pass over: it gives no bytes, or does not parse.
func (t *fontStore) program(ctx context.Context, doc *document.Document, candidate TextFontCandidate) (*embed.Font, error) {
	if candidate.Key != nil {
		if font, ok := t.read[candidate.Key]; ok {
			return font, nil
		}
	}
	data, err := candidate.Program(ctx)
	if err != nil {
		return nil, err
	}
	var font *embed.Font
	if len(data) > 0 {
		if font, err = t.load(ctx, data); err != nil {
			if doc != nil {
				doc.Logger.Debug("text font: skipping a program that does not parse", "err", err)
			}
			font = nil
		}
	}
	// A program that did not parse because ctx ended is not one to pass over.
	if candidate.Key != nil && ctx.Err() == nil {
		if t.read == nil {
			t.read = make(map[any]*embed.Font)
		}
		t.read[candidate.Key] = font
	}
	return font, nil
}

// load parses data under ctx, once per distinct program.
func (t *fontStore) load(ctx context.Context, data []byte) (*embed.Font, error) {
	key := sha256.Sum256(data)
	if f, ok := t.loaded[key]; ok {
		return f, nil
	}
	f, err := embed.Load(ctx, data)
	if err != nil {
		return nil, err
	}
	if t.loaded == nil {
		t.loaded = make(map[[32]byte]*embed.Font)
	}
	t.loaded[key] = f
	return f, nil
}

// shared returns the embedded font of font, a program the store loaded,
// allocating its object at the first call. identity asks for codes that are
// glyph IDs ([embed.Font.NewIdentitySubset]): one program drawn with in both
// shapes is two fonts.
func (t *fontStore) shared(alloc *writer.ObjAllocator, font *embed.Font, identity bool) *sharedTextFont {
	for _, s := range t.fonts {
		if s.font == font && s.identity == identity {
			return s
		}
	}
	s := &sharedTextFont{font: font, identity: identity, ref: alloc.Alloc(ast.PdfNull{})}
	if identity {
		s.sub = font.NewIdentitySubset()
	} else {
		s.sub = font.NewSubset()
	}
	t.fonts = append(t.fonts, s)
	return s
}

// place gives the objects of every font drawn with the numbers they are
// written at, so that they stand after what the edit that first drew with the
// font wrote, whenever [fontStore.write] writes them.
func (t *fontStore) place(alloc *writer.ObjAllocator) {
	for _, s := range t.fonts {
		if !s.placed {
			s.sub.Reserve(alloc)
			s.placed = true
		}
	}
}

// write writes every font drawn with since it was last written, subset to
// the glyphs recorded.
func (t *fontStore) write(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
	t.place(alloc)
	var d writer.Deflater
	for _, s := range t.fonts {
		if !s.stale {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.sub.Write(ctx, alloc, &d, textFontLogger(doc), s.ref, ast.PdfIndirectRef{}); err != nil {
			return fmt.Errorf("embedding a font: %w", err)
		}
		s.stale = false
	}
	return nil
}

// distinctRunes returns the characters of text in order, each once.
func distinctRunes(text string) []rune {
	var out []rune
	seen := make(map[rune]bool)
	for _, r := range text {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// describeRunes names runes for a message: the first few quoted, the rest
// counted.
func describeRunes(runes []rune) string {
	if len(runes) == 0 {
		return "every character"
	}
	parts := make([]string, 0, maxUncoveredListed+1)
	for i, r := range runes {
		if i == maxUncoveredListed {
			parts = append(parts, fmt.Sprintf("and %d more", len(runes)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("%q", r))
	}
	return "no font has " + strings.Join(parts, ", ")
}

// textFontLogger returns the logger font embedding reports through: doc's,
// or nil, which discards, when there is no document.
func textFontLogger(doc *document.Document) *slog.Logger {
	if doc == nil {
		return nil
	}
	return doc.Logger
}
