package pdf

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// seenCopyBoxSlack is how far, in points, a glyph's ink box may reach past
// the box of the run it belongs to and still count among the run's glyphs.
// Not spec-mandated: the run's box is the union of the same glyphs' boxes,
// read by a second extraction of the written page, so the two agree to the
// rounding of the output's numbers.
const seenCopyBoxSlack = 0.5

// unseenSamePageCopies returns the copies of copies, each a
// [models.RedactReport.CopiesOnRedactedPages] entry, that no rendering of after
// shows: a run a later opaque fill, an image, other text or anything else
// paints over, or one drawn in the colour of what lies under it. Such a copy
// is a hidden duplicate of the removed text, not the page's other text, so
// [Writer.Redact] refuses over it.
//
// Each redacted page that holds a copy with boxes is judged as text
// extraction judges white text (see [Reader.judgeWhiteText]), by
// [textScene.showsOwnInk] over the union of the copies' boxes alone: a copy
// is seen when the page drawn without its glyphs differs from the page drawn
// whole inside their boxes, its own ink marking the page there whatever other
// glyph's box also lies there (ISO 32000-1, 8.2: later marks paint over
// earlier ones, so a copy painted over changes nothing). A copy with no boxes
// is spelt only by numbers no text is drawn with and needs no drawing. A page
// that cannot be drawn, or a copy whose glyphs cannot be found, counts as
// unseen: refusing is the answer that leaks nothing. It fails, returning every
// copy, when a limit refuses the drawing of a page ([sceneRefused]).
//
// # Corpus evidence
//
//   - pdfjs issue13971.pdf, the centred quarter: the copy of the removed
//     "tück" drawn plainly below the region, in "Stück", was refused as unseen
//     while the boxes of the large "99" beside it held every pixel it marks;
//     judged by its own ink it shows, and the redaction succeeds reporting it.
func unseenSamePageCopies(ctx context.Context, after *Reader, copies []models.RedactionHit) ([]models.RedactionHit, error) {
	byPage := make(map[int][]int)
	for i, c := range copies {
		if len(c.Boxes) > 0 && len(c.Pages) > 0 {
			byPage[c.Pages[0]] = append(byPage[c.Pages[0]], i)
		}
	}
	if len(byPage) == 0 {
		return nil, nil
	}
	pages, err := after.resolvePages(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		after.logger().Debug("redact: the written pages do not resolve, copies on them count as unseen", slog.Any("err", err))
		return slices.Clone(copies), nil
	}
	var unseen []models.RedactionHit
	for _, pageNum := range slices.Sorted(maps.Keys(byPage)) {
		idx := byPage[pageNum]
		seen, err := seenOnPage(ctx, after, pages, pageNum, copies, idx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if sceneRefused(err) {
				err = fmt.Errorf("%w: drawing page %d to see the copies of removed text on it: %w", ErrRedactionIncomplete, pageNum, err)
				return slices.Clone(copies), limitError(err, after.doc.Limits())
			}
			after.logger().Debug("redact: page left undrawn, its copies count as unseen",
				slog.Int("page", pageNum), slog.Any("err", err))
		}
		for k, i := range idx {
			if err != nil || !seen[k] {
				unseen = append(unseen, copies[i])
			}
		}
	}
	return unseen, nil
}

// seenOnPage draws page pageNum and reports, parallel to idx, whether each
// copy it names shows (see [unseenSamePageCopies]).
func seenOnPage(ctx context.Context, after *Reader, pages []*document.Page, pageNum int, copies []models.RedactionHit, idx []int) ([]bool, error) {
	if pageNum < 1 || pageNum > len(pages) {
		return nil, fmt.Errorf("page %d of %d", pageNum, len(pages))
	}
	pg := pages[pageNum-1]
	s, err := after.readScene(ctx, pg)
	if err != nil {
		return nil, err
	}
	var region [4]float64
	runs := make([][]int, len(idx))
	inks := s.inkIndex()
	for k, i := range idx {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, box := range copies[i].Boxes {
			region = unionBox(region, box)
		}
		runs[k] = spelling(s, s.glyphsWithin(inks, copies[i].Boxes), copies[i].Token)
	}
	return s.showsOwnInk(ctx, after, pg, region, runs)
}

// inkIndex returns an index of the ink boxes of the glyphs of s.
func (s *textScene) inkIndex() *boxIndex {
	boxes := make([][4]float64, len(s.elements))
	for i, el := range s.elements {
		boxes[i] = el.InkBox
	}
	x := newBoxIndex(boxes)
	x.addTo(len(boxes))
	return x
}

// glyphsWithin returns the glyphs of s whose ink box lies within one of boxes,
// up to [seenCopyBoxSlack], in the order the content shows them. inks indexes
// their ink boxes.
func (s *textScene) glyphsWithin(inks *boxIndex, boxes [][4]float64) []int {
	var within []int
	met := 0
	for _, box := range boxes {
		meets := func(ink [4]float64) bool {
			return ink[0] <= box[2]+seenCopyBoxSlack && ink[1] <= box[3]+seenCopyBoxSlack &&
				ink[2] >= box[0]-seenCopyBoxSlack && ink[3] >= box[1]-seenCopyBoxSlack
		}
		if !inks.each(meets, func(i int) bool {
			met++
			if ink := inks.boxes[i]; ink != [4]float64{} && boxWithin(ink, box, seenCopyBoxSlack) {
				within = append(within, i)
			}
			return met <= len(inks.boxes)
		}) {
			// The boxes lie over one another: each glyph is looked at once.
			return s.glyphsWithinAny(boxes)
		}
	}
	slices.Sort(within)
	return slices.Compact(within)
}

// glyphsWithinAny is [textScene.glyphsWithin] by a look at every glyph.
func (s *textScene) glyphsWithinAny(boxes [][4]float64) []int {
	x := newBoxIndex(boxes)
	x.addTo(len(boxes))
	var within []int
	for i, el := range s.elements {
		if el.InkBox != [4]float64{} && x.any(func(box [4]float64) bool { return boxWithin(el.InkBox, box, seenCopyBoxSlack) }) {
			within = append(within, i)
		}
	}
	return within
}

// spelling returns the glyphs of within, glyphs of s in the order the content
// shows them, that spell token: each stretch of consecutive glyphs whose
// characters, white space aside, are the token's. A glyph drawn inside the
// copy's boxes that spells something else, another word set over the copy or
// at the origin of one of its glyphs, is no part of it, and judging the copy
// by its ink would let that glyph's ink show for the copy's. When no stretch
// spells the token, a copy extraction reads differently from how the
// content shows it, every glyph inside the boxes stands for the copy.
func spelling(s *textScene, within []int, token string) []int {
	want := unspaced(token)
	if want == "" {
		return within
	}
	// The characters are compared with the token once each: matched is how many
	// of its bytes the last ones read are, the most there are, and falls back to
	// fewer when the next one differs (Knuth, Morris and Pratt).
	fewer := borders(want)
	matched, read, taken := 0, 0, 0
	// starts holds where in what is read each glyph starts, and in within; those
	// before first start too early for what is still to match.
	var starts []struct{ at, glyph int }
	first := 0
	var out []int
	for n, i := range within {
		text := unspaced(s.elements[i].Text)
		if text == "" {
			continue
		}
		starts = append(starts, struct{ at, glyph int }{read, n})
		for k := range len(text) {
			for matched > 0 && (matched == len(want) || want[matched] != text[k]) {
				matched = fewer[matched-1]
			}
			if want[matched] == text[k] {
				matched++
			}
		}
		read += len(text)
		if matched < len(want) {
			continue
		}
		from := read - len(want)
		for first < len(starts) && starts[first].at < from {
			first++
		}
		// The stretch starts with a glyph, not within one, and after the last.
		if first < len(starts) && starts[first].at == from && from >= taken {
			out = append(out, within[starts[first].glyph:n+1]...)
			taken = read
		}
	}
	if len(out) == 0 {
		return within
	}
	return out
}

// unspaced returns text without its white space.
func unspaced(text string) string {
	if !strings.ContainsFunc(text, unicode.IsSpace) {
		return text
	}
	return strings.Join(strings.Fields(text), "")
}

// borders returns, for each byte of s, the length of the longest string that the
// bytes up to it both start and end with, themselves aside.
func borders(s string) []int {
	out := make([]int, len(s))
	for i := 1; i < len(s); i++ {
		n := out[i-1]
		for n > 0 && s[i] != s[n] {
			n = out[n-1]
		}
		if s[i] == s[n] {
			n++
		}
		out[i] = n
	}
	return out
}

// boxWithin reports inner lying inside outer grown by slack on every side,
// both [minX minY maxX maxY].
func boxWithin(inner, outer [4]float64, slack float64) bool {
	return inner[0] >= outer[0]-slack && inner[1] >= outer[1]-slack &&
		inner[2] <= outer[2]+slack && inner[3] <= outer[3]+slack
}

// seenCopyKey names a copy [Writer.Redact] judged seen: its page, its token
// and its boxes rounded to whole points, so [Writer.WriteTo] can tolerate
// the same copy drawn again at the same place and no other.
func seenCopyKey(page int, token string, boxes [][4]float64) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(page))
	b.WriteByte(0)
	b.WriteString(token)
	for _, box := range boxes {
		for _, v := range box {
			b.WriteByte(0)
			b.WriteString(strconv.FormatInt(int64(math.Round(v)), 10))
		}
	}
	return b.String()
}
