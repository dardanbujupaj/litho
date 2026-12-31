package pdf

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// randomScene is a scene of glyphs, most of them white, among what its page
// paints between them.
func randomScene(r *rand.Rand, glyphs int) *textScene {
	s := &textScene{}
	for range glyphs {
		for r.IntN(3) == 0 {
			k := r.IntN(len(s.painted))
			s.painted[k] = append(s.painted[k], randomBox(r))
		}
		el := models.TextElement{Text: "a", InkBox: randomBox(r), Invisible: r.IntN(5) > 0}
		if r.IntN(20) == 0 {
			el.InkBox = [4]float64{}
		}
		p := &graphics.TextPaint{PaintsBefore: [3]int{len(s.painted[0]), len(s.painted[1]), len(s.painted[2])}}
		if r.IntN(200) == 0 {
			p.Mode = textClipModes
		}
		s.elements, s.paints = append(s.elements, el), append(s.paints, p)
	}
	return s
}

// paintedUnderPlainly is what [textScene.paintedUnder] answers, by a look at
// each mark painted before each glyph.
func paintedUnderPlainly(s *textScene, run []int) bool {
	return slices.ContainsFunc(run, func(i int) bool {
		box := s.elements[i].InkBox
		if box == [4]float64{} {
			return false
		}
		meets := func(b [4]float64) bool { return boxesMeet(box, b) }
		for k, n := range s.paints[i].PaintsBefore {
			if slices.ContainsFunc(s.painted[k][:n], meets) {
				return true
			}
		}
		return s.paints[i].Mode >= textClipModes || slices.ContainsFunc(s.elements[:i], func(el models.TextElement) bool {
			return !el.Invisible && meets(el.InkBox)
		})
	})
}

// TestPaintedUnderFindsWhatLiesUnderEachGlyph expects of the white runs of
// generated pages, short and long enough for their marks to be indexed, the
// answers a look at each mark gives.
func TestPaintedUnderFindsWhatLiesUnderEachGlyph(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(4, 4))
	answers := map[bool]int{}
	for _, glyphs := range []int{5, 50, 400, 400, 400} {
		s := randomScene(r, glyphs)
		for i := 0; i < glyphs; {
			run := []int{i}
			for i++; i < glyphs && r.IntN(3) == 0; i++ {
				run = append(run, i)
			}
			run = slices.DeleteFunc(run, func(i int) bool { return !s.elements[i].Invisible })
			got, err := s.paintedUnder(t.Context(), run)
			if err != nil {
				t.Fatal(err)
			}
			if want := paintedUnderPlainly(s, run); got != want {
				t.Fatalf("run %v of %d glyphs is painted under: %v, want %v", run, glyphs, got, want)
			}
			answers[got]++
		}
		if glyphs == 400 && s.marks == nil {
			t.Errorf("a page of %d glyphs indexes no mark", glyphs)
		}
	}
	if answers[true] < 100 || answers[false] < 100 {
		t.Errorf("%d runs painted under and %d not, too few of one", answers[true], answers[false])
	}
}

// TestPaintedUnderEndsWithItsContext stops at an ended context, whether the
// marks are indexed or not.
func TestPaintedUnderEndsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := randomScene(rand.New(rand.NewPCG(5, 5)), 10)
	if _, err := s.paintedUnder(ctx, []int{0}); err == nil {
		t.Error("paintedUnder answers after its context ended")
	}
}

// randomRects adds to s, a scene of a raster of w by h, runs of glyphs whose
// boxes are small and lie close together or anywhere, some of them empty.
func randomRects(r *rand.Rand, s *textScene, w, h, count int) [][]int {
	s.geo.Width, s.geo.Height = w, h
	runs := make([][]int, count)
	for k := range runs {
		spread := []int{4, w - 8}[r.IntN(2)]
		for range 1 + r.IntN(4) {
			x, y := r.IntN(spread), r.IntN(min(spread, h-8))
			rect := image.Rect(x, y, x+r.IntN(8), y+r.IntN(8))
			if rect.Empty() {
				rect = image.Rectangle{}
			}
			runs[k] = append(runs[k], len(s.rects))
			s.rects = append(s.rects, rect)
		}
	}
	return runs
}

// TestGroupedRunsHoldNoPixelTogether expects each run in the first group none
// of whose runs holds one of its pixels.
func TestGroupedRunsHoldNoPixelTogether(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(7, 7))
	most := 0
	for _, count := range []int{0, 1, 2, 10, 60, 200} {
		s := &textScene{}
		runs := randomRects(r, s, 60, 40, count)
		var pending []int
		for k := range runs {
			if r.IntN(5) > 0 {
				pending = append(pending, k)
			}
		}
		var groups [][]int
		held := map[image.Point][]int{} // the groups that hold each pixel
		for _, k := range pending {
			pixels, taken := map[image.Point]bool{}, map[int]bool{}
			for _, i := range runs[k] {
				for y := s.rects[i].Min.Y; y < s.rects[i].Max.Y; y++ {
					for x := s.rects[i].Min.X; x < s.rects[i].Max.X; x++ {
						pixels[image.Pt(x, y)] = true
						for _, g := range held[image.Pt(x, y)] {
							taken[g] = true
						}
					}
				}
			}
			g := 0
			for taken[g] {
				g++
			}
			if g == len(groups) {
				groups = append(groups, nil)
			}
			groups[g] = append(groups[g], k)
			for p := range pixels {
				held[p] = append(held[p], g)
			}
		}
		found, err := s.newRunGroups(t.Context(), runs, pending)
		if err != nil {
			t.Fatal(err)
		}
		var got [][]int
		for len(found.left) > 0 {
			group, err := found.next(t.Context())
			if err != nil || len(group) == 0 {
				t.Fatalf("%d runs: group %d is %v, %v", count, len(got), group, err)
			}
			got = append(got, group)
		}
		if !slices.EqualFunc(got, groups, slices.Equal) {
			t.Fatalf("%d runs: groups %v, want %v", count, got, groups)
		}
		most = max(most, len(groups))
	}
	if most < 20 {
		t.Errorf("%d groups at the most, want a pile of many runs", most)
	}
}

// randomDrawing returns a drawing of w by h pixels, black where changed says so.
func randomDrawing(w, h int, changed func() bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for p := range w * h {
		// The blue of a pixel tells its place.
		copy(img.Pix[4*p:], []byte{255, 255, byte(p), 255})
		if changed() {
			img.Pix[4*p] = 0
		}
	}
	return img
}

// TestARunIsSeenByThePixelsItHoldsAlone compares the runs seen, the colours told
// of each and the boxes that hold a change with a count of the boxes over each
// pixel, for runs that lie over one another and share glyphs.
func TestARunIsSeenByThePixelsItHoldsAlone(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(6, 6))
	const w, h = 60, 40
	answers := map[inkVerdict]int{}
	for range 300 {
		s := &textScene{with: randomDrawing(w, h, func() bool { return false })}
		runs := randomRects(r, s, w, h, 1+r.IntN(12))
		without := randomDrawing(w, h, func() bool { return r.IntN(30) == 0 })
		judged := make([]int, len(s.rects))
		for i := range judged {
			judged[i] = i
		}
		s.elements = make([]models.TextElement, len(judged))
		for k := range runs {
			if i := r.IntN(len(judged)); r.IntN(3) == 0 && !slices.Contains(runs[k], i) {
				runs[k] = append(runs[k], i)
			}
		}
		var which []int
		want, wantColours := make([]inkVerdict, len(runs)), make([][]byte, len(runs))
		for k, run := range runs {
			if r.IntN(6) == 0 {
				continue
			}
			which = append(which, k)
			changedIn := map[int]bool{}
			for p := range w * h {
				at, all, own := image.Pt(p%w, p/w), 0, 0
				changed := without.Pix[4*p] == 0
				for i, rect := range s.rects {
					if at.In(rect) {
						all++
						changedIn[i] = changedIn[i] || changed
						if slices.Contains(run, i) {
							own++
						}
					}
				}
				if changed && own > 0 && own == all {
					want[k] = inkSeen
					wantColours[k] = append(wantColours[k], without.Pix[4*p:4*p+3]...)
				}
			}
			answers[want[k]]++
			changed := s.changesOf(without)
			for i, rect := range s.rects {
				if got := changed.in(rect); got != changedIn[i] {
					t.Fatalf("%v holds a change: %v, want %v", rect, got, changedIn[i])
				}
			}
		}
		got, colours := make([]inkVerdict, len(runs)), make([][]byte, len(runs))
		told := func(k int, _, without []byte) { colours[k] = append(colours[k], without...) }
		if err := s.markSeen(t.Context(), judged, runs, which, without, told, got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) || !slices.EqualFunc(colours, wantColours, slices.Equal) {
			t.Fatalf("runs %v of %v: %v, want %v", runs, s.rects, got, want)
		}
		clear(got)
		if err := s.markSeen(t.Context(), judged, runs, which, without, nil, got); err != nil || !slices.Equal(got, want) {
			t.Fatalf("runs %v of %v, no colours told: %v, %v, want %v", runs, s.rects, got, err, want)
		}
	}
	if answers[inkSeen] < 100 || answers[inkUnseen] < 100 {
		t.Errorf("%d runs seen and %d not, too few of one", answers[inkSeen], answers[inkUnseen])
	}
}

// TestGlyphsWithinTheBoxesOfAWord compares the glyphs found in boxes, few of
// them or enough to lie over one another, with a look at each glyph and box.
func TestGlyphsWithinTheBoxesOfAWord(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(9, 9))
	found := map[bool]int{}
	for range 200 {
		s := randomScene(r, 60)
		for i := range s.elements {
			b := &s.elements[i].InkBox
			b[0], b[1], b[2], b[3] = min(b[0], b[2]), min(b[1], b[3]), max(b[0], b[2]), max(b[1], b[3])
		}
		boxes := make([][4]float64, r.IntN(40))
		for i := range boxes {
			x, y := randomSide(r), randomSide(r)
			if r.IntN(100) == 0 {
				x, y = 0, 0 // where a glyph of no box is said to lie
			}
			boxes[i] = [4]float64{x, y, x + 60*r.Float64(), y + 60*r.Float64()}
		}
		var want []int
		for i, el := range s.elements {
			in := el.InkBox != [4]float64{} && slices.ContainsFunc(boxes, func(b [4]float64) bool { return boxWithin(el.InkBox, b, seenCopyBoxSlack) })
			if in {
				want = append(want, i)
			}
			found[in]++
		}
		if got := s.glyphsWithin(s.inkIndex(), boxes); !slices.Equal(got, want) {
			t.Fatalf("glyphs %v found in %v, want %v", got, boxes, want)
		}
	}
	if found[true] < 100 || found[false] < 100 {
		t.Errorf("%d glyphs in a box and %d in none, too few of one", found[true], found[false])
	}
}

// spellingPlainly is what [spelling] answers, by a comparison from each glyph.
func spellingPlainly(s *textScene, within []int, token string) []int {
	want := strings.Join(strings.Fields(token), "")
	if want == "" {
		return within
	}
	var out []int
	for start := 0; start < len(within); start++ {
		if strings.TrimSpace(s.elements[within[start]].Text) == "" {
			continue
		}
		var got strings.Builder
		for end := start; end < len(within); end++ {
			got.WriteString(strings.Join(strings.Fields(s.elements[within[end]].Text), ""))
			if !strings.HasPrefix(want, got.String()) {
				break
			}
			if got.Len() == len(want) {
				out = append(out, within[start:end+1]...)
				start = end
				break
			}
		}
	}
	if len(out) == 0 {
		return within
	}
	return out
}

// TestSpellingFindsEachStretch compares the glyphs that spell a word with those
// a comparison from each glyph finds, over glyphs of no, one and more characters.
func TestSpellingFindsEachStretch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(10, 10))
	texts := []string{"a", "a", "a", "b", "b", "ab", "ba", " ", "", " a", "a b", "aab"}
	stretches := 0
	for range 3000 {
		s := &textScene{}
		var within []int
		for i := range r.IntN(40) {
			s.elements = append(s.elements, models.TextElement{Text: texts[r.IntN(len(texts))]})
			if r.IntN(8) > 0 {
				within = append(within, i)
			}
		}
		var token strings.Builder
		for range r.IntN(5) {
			token.WriteString(texts[r.IntN(len(texts))])
		}
		got, want := spelling(s, within, token.String()), spellingPlainly(s, within, token.String())
		if !slices.Equal(got, want) {
			t.Fatalf("%q spelled by %v, want %v, in %+v", token.String(), got, want, s.elements)
		}
		if len(want) < len(within) {
			stretches++
		}
	}
	if stretches < 1000 {
		t.Errorf("%d words spelled by some of the glyphs, too few", stretches)
	}
}

// TestARunOfGlyphsAtOnePlaceShows measures the contrast of 65,536 letters drawn
// at one place, whose glyph boxes all hold the same pixels.
func TestARunOfGlyphsAtOnePlaceShows(t *testing.T) {
	t.Parallel()
	r := openLimited(t, layeredPDF("BT 0.8 g /F1 12 Tf -6.672 Tc 10 100 Td ("+strings.Repeat("a", 1<<16)+") Tj ET"), models.Limits{})
	if rep, err := r.CheckTextContrast(t.Context(), 1); err != nil || rep.Judged != 1 || len(rep.Failures) != 1 {
		t.Errorf("CheckTextContrast judges %d runs, %d of them short, %v, want one and one", rep.Judged, len(rep.Failures), err)
	}
}

// TestWhiteMarksPiledOnOneAnotherAreRead reads 81 white full stops on black, each
// a run of its own and none on another's ink, though more than sixteen of their
// glyph boxes hold one place.
func TestWhiteMarksPiledOnOneAnotherAreRead(t *testing.T) {
	t.Parallel()
	var content strings.Builder
	content.WriteString("0 g 0 0 400 400 re f\n")
	for i := range 81 {
		fmt.Fprintf(&content, "BT 1 g /F1 %d Tf %d %d Td (.) Tj ET BT 0 g /F1 9 Tf 5 5 Td (x) Tj ET\n", 100+3*i%81, 50+20*(i%9), 50+20*(i/9))
	}
	data := layeredPDF(content.String())
	text, err := openLimited(t, data, models.Limits{}).ExtractText(t.Context(), 1)
	if n := strings.Count(text, "."); err != nil || n != 81 {
		t.Errorf("%d full stops read, %v, want 81", n, err)
	}
	if rep, err := openLimited(t, data, models.Limits{}).CheckTextContrast(t.Context(), 1); err != nil || rep.Judged != 81 {
		t.Errorf("CheckTextContrast judges %d runs, %v, want 81", rep.Judged, err)
	}
}

// TestLettersAsLargeAsThePageAreRead reads the white letters of a page whose
// glyph boxes hold most of its pixels a hundred times over, drawn on black.
func TestLettersAsLargeAsThePageAreRead(t *testing.T) {
	t.Parallel()
	letters := strings.Repeat("abdeghnopq", 15) // each as wide as the others
	r := openLimited(t, layeredPDF("0 g 0 0 400 400 re f BT 1 g /F1 600 Tf 30 50 Td -333.5 Tc ("+letters+") Tj ET"), models.Limits{})
	if text, err := r.ExtractText(t.Context(), 1); err != nil || !strings.HasPrefix(text, "abd") {
		t.Errorf("ExtractText = %.40q, %v, want the letters", text, err)
	}
	if rep, err := r.CheckTextContrast(t.Context(), 1); err != nil || rep.Judged != 1 {
		t.Errorf("CheckTextContrast judges %d runs, %v, want one", rep.Judged, err)
	}
	if _, err := r.ExtractUnseenText(t.Context(), 1); err != nil {
		t.Errorf("ExtractUnseenText: %v", err)
	}
}

// TestWhiteTextALimitKeepsFromBeingJudgedIsAnError has every reader of what a
// page shows name the limit that keeps the page from being drawn, rather than
// answer without its white text.
func TestWhiteTextALimitKeepsFromBeingJudgedIsAnError(t *testing.T) {
	t.Parallel()
	content := "0 g 0 0 400 400 re f BT 1 g /F1 20 Tf 50 200 Td (Shown) Tj ET"
	r := openLimited(t, layeredPDF(content), models.Limits{MaxRenderPixels: 100})
	ctx := t.Context()
	for name, read := range map[string]func() error{
		"ExtractText":         func() error { _, err := r.ExtractText(ctx, 1); return err },
		"ExtractAllText":      func() error { _, err := r.ExtractAllText(ctx); return err },
		"ExtractTextElements": func() error { _, err := r.ExtractTextElements(ctx, 1); return err },
		"ExtractTables":       func() error { _, err := r.ExtractTables(ctx, 1); return err },
		"CheckTextContrast":   func() error { _, err := r.CheckTextContrast(ctx, 1); return err },
		"ExtractUnseenText":   func() error { _, err := r.ExtractUnseenText(ctx, 1); return err },
	} {
		t.Run(name, func(t *testing.T) { wantLimit(t, read(), "MaxRenderPixels") })
	}
	if text, err := r.ExtractText(ctx, 1, WithInvisibleText()); err != nil || text != "Shown" {
		t.Errorf("ExtractText with invisible text = %q, %v", text, err)
	}
	r = openLimited(t, layeredPDF("BT 1 g /F1 20 Tf 50 200 Td (Bare) Tj 0 g 0 -50 Td (Black) Tj ET"), models.Limits{MaxRenderPixels: 100})
	if text, err := r.ExtractText(ctx, 1); err != nil || text != "Black" {
		t.Errorf("ExtractText of white text on the bare page = %q, %v, want it left out without a drawing", text, err)
	}
}

// TestRedactNamesTheLimitThatHidesTheCopies refuses, naming the limit, a
// redaction whose copies on the page cannot be drawn within it.
func TestRedactNamesTheLimitThatHidesTheCopies(t *testing.T) {
	t.Parallel()
	w := NewWriter(openLimited(t, samePageCopyPDF("visible"), models.Limits{MaxRenderPixels: 100}))
	defer w.Close()
	report, err := w.Redact(t.Context(), []models.RedactRegion{coversSecret}, WithoutRedactionPixelCheck())
	wantLimit(t, err, "MaxRenderPixels")
	if !errors.Is(err, ErrRedactionIncomplete) || report == nil || len(report.SurvivingCopies) != 1 {
		t.Errorf("Redact = %+v, %v, want ErrRedactionIncomplete and the copy", report, err)
	}
}

// TestReadingWhiteTextFollowsItsGlyphs reads a page of one long white line, in
// time of its glyphs and not of their square.
func TestReadingWhiteTextFollowsItsGlyphs(t *testing.T) {
	r := openLimited(t, layeredPDF("BT 1 g /F1 2 Tf 10 100 Td ("+strings.Repeat("a", 100_000)+") Tj ET"), models.Limits{})
	start := time.Now()
	if text, err := r.ExtractText(t.Context(), 1); err != nil || text != "" {
		t.Errorf("ExtractText = %.20q, %v, want nothing", text, err)
	}
	if took := time.Since(start); took > testlimit.Duration(time.Second) {
		t.Errorf("read in %v", took)
	}
}

// TestJudgingAGlyphCostsNoOther gives each step that judges glyphs, copies or
// runs as many of them at one place, or as far apart as the page is wide, and
// expects it to look at each a few times.
func TestJudgingAGlyphCostsNoOther(t *testing.T) {
	const n = 50_000
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	for name, judge := range map[string]func(t *testing.T){
		"white glyphs beside as many marks": func(t *testing.T) {
			s := &textScene{painted: [3][][4]float64{make([][4]float64, n)}}
			for i := range n {
				x, y := float64(i%1000), float64(i/1000)
				s.painted[0][i] = [4]float64{x, y, x + 0.4, y + 1}
				s.elements = append(s.elements, models.TextElement{Invisible: true, InkBox: [4]float64{x + 0.5, y, x + 0.9, y + 1}})
				s.paints = append(s.paints, &graphics.TextPaint{PaintsBefore: [3]int{n}})
			}
			if under, err := s.paintedUnder(t.Context(), all); under || err != nil {
				t.Errorf("painted under: %v, %v, want nothing", under, err)
			}
		},
		"glyphs of one pixel": func(t *testing.T) {
			s := &textScene{}
			s.geo.Matrix = geom.Identity
			for i := range n {
				s.elements = append(s.elements, models.TextElement{X: float64(i%1000) / 1000, Y: float64(i/1000) / 1000})
			}
			if got := len(s.places().members); got != 1 {
				t.Errorf("%d places, want one: each glyph lies as near the next as a place is wide", got)
			}
		},
		"glyphs of one place the page draws in part": func(t *testing.T) {
			s := &textScene{elements: make([]models.TextElement, n)}
			places := s.places()
			hits := make([]bool, n)
			o := newGlyphOmitter(places, []int{n - 1}, all[n-1:], hits)
			for range n {
				if !o.omitGlyph(geom.Point{}) {
					t.Fatal("a glyph shown where a marked one lies stays in")
				}
			}
			if !hits[n-1] || hits[0] {
				t.Error("the glyph marked is not the one left out")
			}
		},
		"glyphs as large as the page": func(t *testing.T) {
			s := &textScene{elements: make([]models.TextElement, n), rects: make([]image.Rectangle, n)}
			s.geo.Width, s.geo.Height = 1000, 1000
			s.with = image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
			without := image.NewNRGBA(s.with.Rect)
			without.Pix[0] = 255
			runs := make([][]int, n)
			for i := range n {
				s.rects[i], runs[i] = image.Rect(min(i, 1), 0, 1000, 1000), all[i:i+1]
			}
			if _, err := s.inkMask(t.Context(), all, 1<<20); err != nil {
				t.Error(err)
			}
			verdicts := make([]inkVerdict, n)
			if err := s.markSeen(t.Context(), all, runs, all, without, nil, verdicts); err != nil || verdicts[0] != inkSeen || verdicts[1] == inkSeen {
				t.Errorf("runs judged %v, %v, want the first alone seen", verdicts[:2], err)
			}
			changed := s.changesOf(without)
			if !changed.in(s.rects[0]) || slices.ContainsFunc(s.rects[1:], changed.in) {
				t.Error("the pixel that changed is not in the first box alone")
			}
		},
		"runs that each hold every pixel": func(t *testing.T) {
			s := &textScene{rects: make([]image.Rectangle, n)}
			s.geo.Width, s.geo.Height = 1000, 1000
			runs := make([][]int, n)
			for i := range n {
				s.rects[i], runs[i] = image.Rect(0, 0, 1000, 1000), all[i:i+1]
			}
			groups, err := s.newRunGroups(t.Context(), runs, all)
			if err != nil {
				t.Fatal(err)
			}
			for i := range 16 {
				if group, err := groups.next(t.Context()); err != nil || !slices.Equal(group, all[i:i+1]) {
					t.Fatalf("group %v, %v, want run %d alone", group, err, i)
				}
			}
		},
		"a run many runs copy a glyph of": func(t *testing.T) {
			s := &textScene{}
			runs := [][]int{all}
			for i := range 2 * n {
				s.elements = append(s.elements, models.TextElement{
					Text: string(rune('a' + i%n%26)), X: float64(i % n), Y: float64(i/n) / 100, Width: 1, FontSize: 1, Chunk: i / n,
				})
				if i >= n {
					runs = append(runs, []int{i})
				}
			}
			stacks, err := s.stackRuns(t.Context(), runs, nil)
			if err != nil || len(stacks) != 1 {
				t.Errorf("%d stacks, %v, want one", len(stacks), err)
			}
		},
		"glyphs that each copy the one before": func(t *testing.T) {
			s := &textScene{elements: make([]models.TextElement, n), copies: make([]int, n)}
			for i := range s.copies {
				s.copies[i], s.elements[i].Text = i-1, "a"
			}
			if got := s.copiedBy([][]int{all[:n-1]}, [][]int{all[n-1:]}, true); !got[0] {
				t.Error("the run is not copied by its last copy")
			}
		},
		"a word the glyphs start to spell again and again": func(t *testing.T) {
			s := &textScene{elements: make([]models.TextElement, n)}
			for i := range s.elements {
				s.elements[i].Text = "a"
			}
			s.elements[n-1].Text = "b"
			if got := spelling(s, all, strings.Repeat("a", 9_999)+"b"); !slices.Equal(got, all[n-10_000:]) {
				t.Errorf("%d glyphs spell it, want the last 10,000", len(got))
			}
		},
		"copies of removed words": func(t *testing.T) {
			s := &textScene{}
			var boxes [][4]float64
			for i := range n {
				x, y := float64(i%1000), float64(i/1000)
				boxes = append(boxes, [4]float64{x, y, x + 0.4, y + 1})
				s.elements = append(s.elements, models.TextElement{InkBox: boxes[i]})
			}
			inks := s.inkIndex()
			if got := s.glyphsWithin(inks, boxes); !slices.Equal(got, all) {
				t.Errorf("%d glyphs found, want %d", len(got), n)
			}
			// As many words, each once.
			for i := range n {
				if got := s.glyphsWithin(inks, boxes[i:i+1]); !slices.Equal(got, all[i:i+1]) {
					t.Fatalf("glyphs %v found, want %d", got, i)
				}
			}
			// Boxes that each hold every glyph.
			for i := range boxes {
				boxes[i] = [4]float64{0, 0, 1000, 1000}
			}
			if got := s.glyphsWithin(inks, boxes); !slices.Equal(got, all) {
				t.Errorf("%d glyphs found in boxes of the page, want %d", len(got), n)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			judge(t)
			if took := time.Since(start); took > testlimit.Duration(time.Second) {
				t.Errorf("judged in %v", took)
			}
		})
	}
}
