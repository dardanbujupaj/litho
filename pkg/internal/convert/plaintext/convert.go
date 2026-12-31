package plaintext

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/textfile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxParagraphRunes bounds the characters one [text.Fonts.Layout] call lays
// out. Anti-DoS guard, not spec-mandated: shaping holds a few hundred bytes a
// character, so a source of one huge line would otherwise ask for gigabytes
// in one call. A longer source line is laid out in pieces of this length, the
// last line of each left to the next ([layouter.unplaced]), so that its lines
// break where they would in one piece. 65,536 characters fill some twenty
// pages.
const maxParagraphRunes = 1 << 16

// maxMissingGlyphWarnings bounds the distinct characters reported as
// missing. Anti-DoS guard, not spec-mandated: a source can hold every code
// point once, and a warning a character would then outweigh the document.
// One more warning says the list stops.
const maxMissingGlyphWarnings = 256

// readBufferBytes is how much of the source the converter holds at once:
// it reads the source in pieces of this size, and a source line longer
// than a piece is gathered character by character into the paragraph
// being built, at most [maxParagraphRunes] of them.
const readBufferBytes = 64 << 10

// paragraphCost is what the P element of one source line costs the
// conversion's memory budget: the element and its slot in the Document
// element, which live until the document is written, and the dictionary
// the writer builds for it, and copies once, when it writes the structure
// tree at the end.
//
// # Corpus evidence
//
//   - probe, text: 1 MiB of 70-character lines, 14,768 P elements of one
//     marked run each, holds 9.4 MB of live heap in the structure tree as
//     the writer writes it, about 640 bytes a line.
//   - probe, text: the 16 MiB cost input, 31,026 P elements and about
//     191,500 marked runs, holds 24 MB there: the elements, their
//     dictionaries and their copies.
const paragraphCost = 640

// markedRunCost is what one glyph run placed on a page costs the
// conversion's memory budget beyond its glyphs, which the page gives back
// once handed over: its marked-content sequence, an entry of the page's
// ParentTree array and one of its element's kids, which live until the
// document is written. See [paragraphCost] for the measurements.
const markedRunCost = 64

// Convert lays src out as a Document.
//
// It reads src to its end in pieces, at most o.MaxInputBytes bytes, once for
// its encoding ([textfile.Open]), then again to lay each source line out as
// it arrives, and returns an error wrapping [limits.ErrInputTooLarge] past
// them; src is never closed. A src that does not seek is kept meanwhile: in
// memory up to o.SourceHold bytes, in a temp file past them. It
// returns an error wrapping [typeset.ErrInvalidOptions] for opts out of range or a
// nil fonts, [text.ErrNoFonts] when fonts indexed no face, [limits.ErrTooManyPages]
// when the layout needs more than o.MaxPages pages, and ctx's error when ctx
// ends first.
//
// The document always has at least one page, blank for an empty source. Its
// output depends on the bytes of src, opts and the faces fonts indexed alone.
// See the package documentation for the layout rules.
//
// With [Options.Sink], each page goes to the sink once the next one starts
// or the source ends, its glyphs given back to the conversion's memory
// budget, and the document returned holds no page: its warnings name the
// pages in the order they were handed over. An error the sink returns ends
// the conversion with it.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts Options) (*typeset.Document, error) {
	// The instances of variable fonts the conversion draws belong to it.
	fonts = fonts.ForConversion()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	style := text.Style{Families: o.FontFamilies, Size: o.FontSize, Color: typeset.Black, Lang: o.DefaultLang}
	face := fonts.Match(style)
	if face == nil {
		return nil, fmt.Errorf("matching %s: %w", warn.Shown(strings.Join(o.FontFamilies, ", ")), text.ErrNoFonts)
	}
	m := face.Metrics(o.FontSize)
	l := &layouter{
		fonts:      fonts,
		opts:       o,
		style:      style,
		ascent:     m.Ascent,
		descent:    m.Descent,
		lineHeight: o.FontSize * o.LineHeight,
		width:      o.PageWidth - o.MarginLeft - o.MarginRight,
		bottom:     o.PageHeight - o.MarginBottom,
		root:       &typeset.StructElem{Role: "Document"},
		elems:      1,
		seen:       make(map[rune]bool),
		mem:        limits.BudgetFrom(ctx),
	}
	in, err := textfile.Open(ctx, src, o.Locale, office.SourceOptions{MaxBytes: o.MaxInputBytes, Hold: o.SourceHold, Dir: o.TempDir})
	if err != nil {
		return nil, err
	}
	l.doc.Warnings = in.Warnings
	if in.LeastPages(l.linesPerPage()) > int64(o.MaxPages) {
		// Its line ends alone say so: nothing is laid out for it.
		err = limits.TooManyPages(o.MaxPages)
	} else {
		err = l.run(ctx, in)
	}
	if cerr := in.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if l.pages == 0 {
		if err := l.newPage(ctx); err != nil {
			return nil, err
		}
	}
	if err := l.handOver(ctx); err != nil {
		return nil, err
	}
	l.doc.Structure = l.root
	l.doc.Metadata.Lang = o.DefaultLang
	return &l.doc, nil
}

// source reads the plain text source, UTF-8, a piece of [readBufferBytes]
// at a time.
type source struct {
	r *bufio.Reader
}

// next returns the next character, as [utf8.DecodeRune] reads it from the
// rest of the source: a lone invalid byte reads as U+FFFD of size 1. ok is
// false at the end of the source.
func (s *source) next() (r rune, ok bool, err error) {
	r, _, err = s.r.ReadRune()
	if err == io.EOF { // a failed read may wrap it
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("reading the source: %w", err)
	}
	return r, true, nil
}

// skipLF drops the next byte when it is a line feed, the second byte of a
// CR LF pair.
func (s *source) skipLF() error {
	b, err := s.r.ReadByte()
	if err == io.EOF { // a failed read may wrap it
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the source: %w", err)
	}
	if b != '\n' {
		// A byte just read always goes back.
		return s.r.UnreadByte()
	}
	return nil
}

// layouter flows paragraphs down pages. It lives for one [Convert] call.
type layouter struct {
	fonts *text.Fonts
	opts  Options
	style text.Style

	ascent, descent, lineHeight float64
	// width is the line width, bottom the lowest a line's descent may reach.
	width, bottom float64

	doc typeset.Document
	// page is the page being filled, nil before the first and once handed
	// over; pages counts the pages begun.
	page  *typeset.Page
	pages int
	// mem is the conversion's budget, which the glyphs of a page handed
	// over are given back to.
	mem *limits.Budget
	// next is the baseline of the next line on page, and onPage the lines
	// already placed on it.
	next   float64
	onPage int
	// breaks counts the form feeds met since the last line placed.
	breaks int

	root *typeset.StructElem
	// elems counts the elements of root's tree and elemsCost what they and
	// their marked runs cost mem; untagged is set once the sink writes the
	// document without tags, and no line has an element from then on.
	elems, elemsCost int64
	untagged         bool
	// para is the P element of the source line being laid out, nil until it
	// places a run.
	para *typeset.StructElem

	// space is the space tab stops are counted in, measured at the first
	// tab.
	space space
	seen  map[rune]bool
	// emojiWarned reports that the missing emoji warning was given.
	emojiWarned bool
	truncated   bool
}

// run reads the source, UTF-8, and lays out every source line.
func (l *layouter) run(ctx context.Context, src io.Reader) error {
	// The read buffer is all the conversion holds of its source.
	if err := l.mem.ChargeUnits(1, readBufferBytes, "the source"); err != nil {
		return err
	}
	defer l.mem.Release(readBufferBytes)
	in := &source{r: bufio.NewReaderSize(src, readBufferBytes)}
	var (
		buf strings.Builder
		// runes counts the characters in buf, tabs its tabs.
		runes, tabs int
		// begun records that a piece of the current source line ended, at a
		// form feed or at [maxParagraphRunes]: an empty rest takes no line.
		begun bool
	)
	// flush lays out the piece in buf, which more of its source line follows
	// when more is set: buf then holds what that piece left to the next.
	flush := func(more bool) error {
		if buf.Len() == 0 {
			return nil
		}
		s := buf.String()
		if last, _ := utf8.DecodeLastRuneInString(s); isForcedBreak(last) {
			more = false // what follows starts a line whatever this piece does
		}
		lay := l.paragraph
		if tabs > 0 {
			lay = l.tabbed
		}
		rest, err := lay(ctx, s, more)
		if err != nil {
			return err
		}
		buf.Reset()
		buf.WriteString(rest)
		runes, tabs = utf8.RuneCountInString(rest), strings.Count(rest, "\t")
		if more && rest == "" {
			l.doc.Warnings = append(l.doc.Warnings, typeset.Warning{
				Code:    warn.LimitReached,
				Effect:  warn.Approximated,
				Message: fmt.Sprintf("a source line whose printed lines hold more than %d characters each was laid out in pieces of %d, each starting a new line", maxParagraphRunes/2, maxParagraphRunes),
				Page:    l.pages,
			})
		}
		return nil
	}
	endLine := func() error {
		if buf.Len() == 0 && !begun {
			if err := l.place(ctx, nil); err != nil {
				return err
			}
		}
		err := flush(false)
		l.para = nil
		begun = false
		return err
	}

	for {
		r, ok, err := in.next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		// A lone invalid byte decodes as RuneError of size 1; a valid
		// U+FFFD is three bytes. Both read as U+FFFD.
		switch r {
		case '\r':
			if err := in.skipLF(); err != nil {
				return err
			}
			fallthrough
		case '\n':
			if err := endLine(); err != nil {
				return err
			}
			continue
		case '\f':
			if err := flush(false); err != nil {
				return err
			}
			l.para = nil
			l.breaks++
			begun = true
			continue
		case '\t':
			buf.WriteByte('\t')
			runes++
			tabs++
		default:
			buf.WriteRune(r)
			runes++
		}
		if runes >= maxParagraphRunes {
			if err := flush(true); err != nil {
				return err
			}
			begun = true
		}
	}
	return flush(false)
}

// paragraph lays s, a piece of one source line, out at the line width and
// places its lines. more says that more of the source line follows s: the last
// line is then not placed when [layouter.unplaced] returns its text, which
// paragraph returns to lay out before what follows.
func (l *layouter) paragraph(ctx context.Context, s string, more bool) (rest string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	lines, rep, err := l.fonts.Layout(ctx, []text.Run{{Text: s, Style: l.style}}, l.width, text.Options{Whitespace: text.Preserve})
	if err != nil {
		return "", fmt.Errorf("laying out a line of text: %w", err)
	}
	if more {
		if rest = l.unplaced(s, lines); rest != "" {
			lines = lines[:len(lines)-1]
		}
	}
	if len(lines) == 0 {
		// A piece of characters Layout drops, such as control characters,
		// draws nothing and takes a line as an empty line does.
		if err := l.place(ctx, nil); err != nil {
			return "", err
		}
	}
	first := 0
	for i := range lines {
		if err := l.place(ctx, lines[i].Runs); err != nil {
			return "", err
		}
		if i == 0 {
			first = l.pages
		}
	}
	l.report(rep, first)
	return rest, nil
}

// unplaced returns the end of s the last of lines, the lines of s, draws, and
// gives the glyphs of that line back to the budget. It returns "" when s has
// one line, when the last one holds more than half of [maxParagraphRunes],
// which would be laid out again for few characters more, and when the glyphs
// do not say which characters they draw.
func (l *layouter) unplaced(s string, lines []text.Line) string {
	if len(lines) < 2 {
		return ""
	}
	drawn, last := 0, 0
	for i := range lines {
		last = 0
		for _, run := range lines[i].Runs {
			for g := range run.Glyphs {
				last += utf8.RuneCountInString(run.GlyphText(g))
			}
		}
		drawn += last
	}
	total := 0
	for _, r := range s {
		if takesPlace(r) {
			total++
		}
	}
	if drawn != total {
		return ""
	}
	rest := lastRunes(s, last)
	if utf8.RuneCountInString(rest) > maxParagraphRunes/2 {
		return ""
	}
	dropped := typeset.Page{}
	for _, run := range lines[len(lines)-1].Runs {
		dropped.Content = append(dropped.Content, run)
	}
	l.mem.Release(typeset.TextHeld(&dropped))
	return rest
}

// takesPlace reports a character a line draws: neither a control character nor
// a forced break.
func takesPlace(r rune) bool { return !unicode.IsControl(r) && !isForcedBreak(r) }

// lastRunes returns the end of s that starts at its n-th last character that
// takes a place on a line, a tab among them, "" for n of 0.
func lastRunes(s string, n int) string {
	at := len(s)
	for i := len(s); n > 0 && i > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
		if takesPlace(r) || r == '\t' {
			at, n = i, n-1
		}
	}
	return s[at:]
}

// report warns of what a laid-out paragraph whose first line is on page
// first could not draw; first is 0 for a paragraph that placed no line.
func (l *layouter) report(rep text.Report, first int) {
	if first == 0 {
		first = l.pages
	}
	l.reportMissing(rep.MissingGlyphs, first)
	if len(rep.MissingEmoji) > 0 && !l.emojiWarned {
		l.emojiWarned = true
		l.doc.Warnings = append(l.doc.Warnings, typeset.Warning{
			Code:    warn.MissingGlyph,
			Effect:  warn.Omitted,
			Message: "no font covers some emoji: drawn blank",
			Page:    first,
		})
	}
}

// place puts one line of runs, nil for a blank line, at the next baseline,
// starting a page when the line does not fit or a form feed asks for one.
func (l *layouter) place(ctx context.Context, runs []*typeset.Text) error {
	if l.page == nil && l.breaks > 0 {
		// The source starts with a form feed: the first page stays blank.
		if err := l.newPage(ctx); err != nil {
			return err
		}
	}
	for ; l.breaks > 0; l.breaks-- {
		if err := l.newPage(ctx); err != nil {
			return err
		}
	}
	if l.page == nil || (l.onPage > 0 && l.next+l.descent > l.bottom) {
		if err := l.newPage(ctx); err != nil {
			return err
		}
	}
	if err := l.tag(ctx, len(runs)); err != nil {
		return err
	}
	for _, run := range runs {
		run.Origin = typeset.Point{X: l.opts.MarginLeft + run.Origin.X, Y: l.next}
		run.Parent = l.para
		l.page.Content = append(l.page.Content, run)
	}
	l.next += l.lineHeight
	l.onPage++
	return nil
}

// linesPerPage returns a number of lines [layouter.place] puts on a page at
// most: one more than fit, for the rounding of its sums.
func (l *layouter) linesPerPage() int64 {
	room := l.bottom - l.descent - l.opts.MarginTop - l.ascent
	return int64(min(max(room, 0)/l.lineHeight, 1<<40)) + 2
}

// tag charges the marked content of a line of n runs, and gives the source
// line being laid out its element when it has none and n is not 0. A
// document of more elements than the sink tags has none.
func (l *layouter) tag(ctx context.Context, n int) error {
	if l.untagged || n == 0 {
		return nil
	}
	cost := int64(n) * markedRunCost
	if l.para == nil {
		if l.opts.Sink != nil {
			tagged, err := l.opts.Sink.Elements(ctx, l.elems+1)
			if err != nil {
				return err
			}
			if !tagged {
				l.untagged = true
				l.root.Kids = nil
				l.mem.Release(l.elemsCost)
				return nil
			}
		}
		cost += paragraphCost
		l.elems++
		l.para = &typeset.StructElem{Role: "P"}
		l.root.Kids = append(l.root.Kids, l.para)
	}
	l.elemsCost += cost
	return l.mem.Charge(cost, "the structure tree")
}

// newPage hands the page being filled over, starts a blank page and moves
// to its first baseline.
func (l *layouter) newPage(ctx context.Context) error {
	if l.pages >= l.opts.MaxPages {
		return limits.TooManyPages(l.opts.MaxPages)
	}
	if err := l.handOver(ctx); err != nil {
		return err
	}
	l.page = &typeset.Page{Width: l.opts.PageWidth, Height: l.opts.PageHeight}
	l.pages++
	if l.opts.Sink == nil {
		l.doc.Pages = append(l.doc.Pages, l.page)
	}
	l.next = l.opts.MarginTop + l.ascent
	l.onPage = 0
	return nil
}

// handOver gives the page being filled to [Options.Sink], when there is
// one, and gives its glyphs back to the budget: the sink keeps none of
// them.
func (l *layouter) handOver(ctx context.Context) error {
	if l.opts.Sink == nil || l.page == nil {
		return nil
	}
	p := l.page
	l.page = nil
	if err := l.opts.Sink.Page(ctx, p); err != nil {
		// The stream names the page it refuses.
		return err
	}
	l.mem.Release(typeset.TextHeld(p))
	return nil
}

// reportMissing warns once for each character of missing not reported yet,
// on page, the page the paragraph that lacks it starts on.
func (l *layouter) reportMissing(missing []rune, page int) {
	for _, r := range missing {
		if l.seen[r] || l.truncated {
			continue
		}
		if len(l.seen) >= maxMissingGlyphWarnings {
			l.truncated = true
			l.doc.Warnings = append(l.doc.Warnings, typeset.Warning{
				Code:    warn.MissingGlyph,
				Effect:  warn.Omitted,
				Message: fmt.Sprintf("more than %d characters no font covers; the others are not listed", maxMissingGlyphWarnings),
				Page:    page,
			})
			return
		}
		l.seen[r] = true
		l.doc.Warnings = append(l.doc.Warnings, typeset.Warning{
			Code:    warn.MissingGlyph,
			Effect:  warn.Omitted,
			Message: fmt.Sprintf("no font covers U+%04X; asked for %s, drawn as the .notdef glyph", r, warn.Shown(strings.Join(l.opts.FontFamilies, ", "))),
			Page:    page,
		})
	}
}
