package text

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"unsafe"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/shaping"
)

// layoutStateClass is the size class of the Go allocator a [layoutState]
// stays within, in bytes: the next class is 1152.
const layoutStateClass = 1024

// TestLayoutState_FitsItsSizeClass locks the state of one layout call
// within [layoutStateClass] bytes. The allocator rounds an object up to a
// size class: a state of 1025 bytes takes 1152, an eighth more for every
// call, which on a sheet of a million cells is a million states.
func TestLayoutState_FitsItsSizeClass(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(layoutState{}); size > layoutStateClass {
		t.Errorf("layoutState is %d bytes, past its size class of %d: move a field out or shrink one", size, layoutStateClass)
	}
}

// TestNewLayoutState_ResolvesARunOffTheHeap locks that resolving the
// styles of a call allocates the state and its tables and nothing for
// each run: a call of two runs of one style allocates no more than a call
// of one. A cell of a sheet is a call of one run, a million of them for a
// large sheet.
func TestNewLayoutState_ResolvesARunOffTheHeap(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	runs := []Run{{Text: "12345", Style: style()}}
	one := func() {
		st, err := newLayoutState(f, runs, nil)
		if err != nil {
			t.Fatal(err)
		}
		st.release()
	}
	one()
	two := func() {
		st, err := newLayoutState(f, []Run{runs[0], runs[0]}, nil)
		if err != nil {
			t.Fatal(err)
		}
		st.release()
	}
	two()
	if a1, a2 := testing.AllocsPerRun(50, one), testing.AllocsPerRun(50, two); a2 > a1 {
		t.Errorf("two runs take %.0f allocations, one run %.0f: want none for a run", a2, a1)
	}
}

// TestSplit_OneItemIsTheSegmenters holds what the itemizer does without the
// segmenter's bidi algorithm to what the segmenter finds for the whole text,
// over texts drawn from several scripts, directions, digits, spaces, marks and
// separators.
func TestSplit_OneItemIsTheSegmenters(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	alphabets := []string{"abc XYZ", "Ab 12.,-", "été\u0301 ", "αβγ ", "абв", "日本語、", "かな", "한국 ", "שלום ", "سلام", "٣٤", "\u200e\u200f", "\u202b\u202c", "\n", "\u2029", "\t ", "ก็", "नि", "😀\u200d", "ᠠ\u202f", "()[]", "\ue000"}
	r := rand.New(rand.NewPCG(7, 7))
	one := 0
	for range 4000 {
		var text []rune
		for range 1 + r.IntN(3) {
			a := []rune(alphabets[r.IntN(len(alphabets))])
			for range 1 + r.IntN(6) {
				text = append(text, a[r.IntN(len(a))])
			}
		}
		st, err := newLayoutState(f, []Run{{Text: string(text), Style: style()}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range []di.Direction{di.DirectionLTR, di.DirectionRTL, di.DirectionTTB} {
			start := r.IntN(len(text))
			in := shaping.Input{Text: text, RunStart: start, RunEnd: start + 1 + r.IntN(len(text)-start), Direction: dir, Size: 12, Language: "en"}
			got, err := st.split(t.Context(), in, fixedFontmap{})
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(st.kit.seg.Split(in, fixedFontmap{}))
			joinSuffixConnectors(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%q[%d:%d] %v: items %+v, want %+v", string(text), in.RunStart, in.RunEnd, dir, got, want)
			}
			if oneItem(in) >= 0 {
				one++
			}
		}
		st.release()
	}
	if one < 1000 {
		t.Errorf("%d texts took the short way: too few to tell", one)
	}
}
