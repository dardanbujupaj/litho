package pdf

import (
	"context"
	"image"
	"math/bits"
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

// TestOwnPixelsAreThoseOfTheGlyphBoxes goes through the pixels of runs whose
// glyph boxes lie close together and of others whose boxes lie far apart, and
// expects each pixel once, in the order of the raster, with its count.
func TestOwnPixelsAreThoseOfTheGlyphBoxes(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(6, 6))
	const w, h = 90, 70
	for range 200 {
		s := &textScene{}
		s.geo.Width, s.geo.Height = w, h
		spread := []int{4, w - 8}[r.IntN(2)]
		counts := make([]uint32, w*h)
		var run []int
		for i := range 1 + r.IntN(6) {
			x, y := r.IntN(spread), r.IntN(min(spread, h-8))
			rect := image.Rect(x, y, x+r.IntN(8), y+r.IntN(8))
			if rect.Empty() {
				rect = image.Rectangle{}
			}
			s.rects, run = append(s.rects, rect), append(run, i)
			for y := rect.Min.Y; y < rect.Max.Y; y++ {
				for x := rect.Min.X; x < rect.Max.X; x++ {
					counts[y*w+x]++
				}
			}
		}
		last := -1
		s.ownPixels(run, func(at int, boxes uint32) bool {
			if at <= last || boxes == 0 || counts[at] != boxes {
				t.Fatalf("pixel %d after %d is held by %d boxes, want %d: %v", at, last, boxes, counts[at], s.rects)
			}
			last, counts[at] = at, 0
			return true
		})
		if at := slices.IndexFunc(counts, func(n uint32) bool { return n != 0 }); at >= 0 {
			t.Fatalf("pixel %d is left out: %v", at, s.rects)
		}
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
// of whose runs holds one of its pixels, and left out when there is none.
func TestGroupedRunsHoldNoPixelTogether(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(7, 7))
	leftOut := 0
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
		var left []int
		held := map[image.Point]int{} // the groups that hold each pixel, a bit each
		for _, k := range pending {
			pixels, taken := map[image.Point]bool{}, 0
			for _, i := range runs[k] {
				for y := s.rects[i].Min.Y; y < s.rects[i].Max.Y; y++ {
					for x := s.rects[i].Min.X; x < s.rects[i].Max.X; x++ {
						pixels[image.Pt(x, y)] = true
						taken |= held[image.Pt(x, y)]
					}
				}
			}
			g := bits.TrailingZeros(^uint(taken))
			if g >= maxSceneOwnDrawings {
				left = append(left, k)
				continue
			}
			if g == len(groups) {
				groups = append(groups, nil)
			}
			groups[g] = append(groups[g], k)
			for p := range pixels {
				held[p] |= 1 << g
			}
		}
		gotGroups, gotLeft, err := s.groupRuns(t.Context(), runs, pending)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(gotGroups, groups, slices.Equal) || !slices.Equal(gotLeft, left) {
			t.Fatalf("%d runs: groups %v, left %v, want %v and %v", count, gotGroups, gotLeft, groups, left)
		}
		leftOut += len(left)
	}
	if leftOut == 0 {
		t.Error("no run is left out")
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
		"runs from one corner of the page to the other": func(t *testing.T) {
			s := &textScene{rects: []image.Rectangle{image.Rect(0, 0, 2, 2), image.Rect(4998, 4998, 5000, 5000)}}
			s.geo.Width, s.geo.Height = 5000, 5000
			held := 0
			for range n / 100 {
				s.ownPixels([]int{0, 1}, func(int, uint32) bool { held++; return true })
			}
			if held != 8*n/100 {
				t.Errorf("%d pixels held, want 8 a run", held)
			}
		},
		"runs that each hold every pixel": func(t *testing.T) {
			s := &textScene{rects: make([]image.Rectangle, n)}
			s.geo.Width, s.geo.Height = 1000, 1000
			runs := make([][]int, n)
			for i := range n {
				s.rects[i], runs[i] = image.Rect(0, 0, 1000, 1000), all[i:i+1]
			}
			groups, left, err := s.groupRuns(t.Context(), runs, all)
			if err != nil || len(groups) != maxSceneOwnDrawings || len(left) != n-len(groups) {
				t.Errorf("%d groups, %d runs left, %v", len(groups), len(left), err)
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
		"copies of one removed word": func(t *testing.T) {
			s := &textScene{}
			var boxes [][4]float64
			for i := range n {
				x, y := float64(i%1000), float64(i/1000)
				boxes = append(boxes, [4]float64{x, y, x + 0.4, y + 1})
				s.elements = append(s.elements, models.TextElement{InkBox: boxes[i]})
			}
			if got := s.glyphsWithin(boxes); !slices.Equal(got, all) {
				t.Errorf("%d glyphs found, want %d", len(got), n)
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
