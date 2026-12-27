package main

import (
	"encoding/json"
	"image"
	"slices"
	"strings"
	"testing"
)

func TestMissingWords(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, golden, got string
		want              []string
	}{
		{"equal", "one two two", "two one two", nil},
		{"a word gone", "one two three", "one three", []string{"two"}},
		{"a repeated word gone once", "two one two", "one two", []string{"two"}},
		{"a number gone among equal ones", "7 8 7", "8 7", []string{"7"}},
		{"parted elsewhere", "Index ... 20 suit ability", "Index...20 suitability", nil},
		{"joined elsewhere", "Link20 end", "end Link 20", nil},
		{"a leader of another length", "Total ........ 5", "Total ..... 5", nil},
		{"a word gone beside one parted elsewhere", "Index20 gone", "Index 20", []string{"gone"}},
		{"a stretch is used once", "ab ab", "a b", []string{"ab"}},
		{"East Asian characters", "数 数字", "数字", []string{"数"}},
		{"marks kept", "กำ กา", "กา", []string{"กํา"}},
		{"a currency sign set apart", "$ 1,234 5€", "$1,234 5 €", nil},
		{"a cell reference gone", "$A$1 $B$2", "$A$1", []string{"B2"}},
		{"an amount gone", "$5 $7", "$ 5 $", []string{"7"}},
		{"more words", "one", "one two", nil},
		{"no text", "one", "", []string{"one"}},
	} {
		if got := missingWords(tc.golden, tc.got); !slices.Equal(got, tc.want) {
			t.Errorf("%s: missingWords(%q, %q) = %q, want %q", tc.name, tc.golden, tc.got, got, tc.want)
		}
	}
}

// TestScoreDiff_CountsMissingWords pins that a word lost to a page of many
// counts, that a word on another page than the reference's does not, that
// the expected text stands for the reference's, and that the fixture matches
// all the same.
func TestScoreDiff_CountsMissingWords(t *testing.T) {
	t.Parallel()

	img := withSquare(40, 40, 10, 10, 10)
	draw := func(int) (image.Image, error) { return img, nil }
	long := strings.Repeat("word ", 200)
	g := &diffGolden{
		text:  &pdfjsReference{NumPages: 2, Pages: []pdfjsRefPage{{PageNumber: 1, Text: long + "moved lost"}, {PageNumber: 2, Text: long}}},
		links: &diffLinkGolden{NumPages: 2},
	}
	doc := diffLithoDoc{pages: []diffLithoPage{{text: long, img: img}, {text: long + "moved", img: img}}}
	noReport := func(int, image.Image, image.Image, pixelDiff) {}
	out := scoreDiff(g, doc, draw, false, "", noReport)
	if out.Outcome != outcomePass || out.Scores[scoreText] < 1-diffScoreTolerance || out.Scores[scoreMissingWords] != 1 || !slices.Equal(out.MissingWords, []string{"lost"}) {
		t.Errorf("a lost word: %s, scores %v, missing %q", out.Outcome, out.Scores, out.MissingWords)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if v := newDiffFeature().Compare("x", raw); !v.Match || !slices.Equal(v.MissingWords, []string{"lost"}) {
		t.Errorf("verdict: %+v", v)
	}
	if out := scoreDiff(g, doc, draw, false, "moved", noReport); out.Scores[scoreMissingWords] != 0 || len(out.MissingWords) != 0 {
		t.Errorf("against the expected text: %v, %q", out.Scores, out.MissingWords)
	}
}

// TestDiffPerFixture_MissingWords pins that one more missing word is a
// regression that names it, one fewer an improvement, and that a baseline
// without the count and a fixture that did not convert compare nothing.
func TestDiffPerFixture_MissingWords(t *testing.T) {
	t.Parallel()

	count := func(n float64) map[string]float64 { return map[string]float64{scoreMissingWords: n} }
	want := baselineFeature{ScoreTolerance: diffScoreTolerance, Scores: map[string]map[string]float64{
		"more": count(1), "fewer": count(2), "same": count(3), "error": count(4), "unrecorded": {},
	}}
	got := baselineFeature{
		Scores:       map[string]map[string]float64{"more": count(2), "fewer": count(1), "same": count(3), "error": {}, "unrecorded": count(5)},
		missingWords: map[string][]string{"more": {"old", "new"}},
	}
	regressions, improvements, missing := diffPerFixture("c / diff", want, got)
	if !slices.Equal(regressions, []string{"c / diff / more / missing_words: got 2, baseline 1: old new"}) {
		t.Errorf("regressions %q", regressions)
	}
	if !slices.Equal(improvements, []string{"c / diff / fewer / missing_words: got 1, baseline 2"}) || len(missing) != 0 {
		t.Errorf("improvements %q, missing %q", improvements, missing)
	}
}

func TestPrintMissingWords(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	printMissingWords(&b, &Scoreboard{Corpora: []*CorpusReport{{Name: "c", Features: []*FeatureReport{{Name: "diff", Verdicts: []Verdict{
		{FixtureID: "a", Match: true, Scores: map[string]float64{scoreMissingWords: 1}, MissingWords: []string{"one"}},
		{FixtureID: "b", Match: true, Scores: map[string]float64{scoreMissingWords: 0}},
		{FixtureID: "d", Scores: map[string]float64{scoreMissingWords: 2}, MissingWords: []string{"two", "three"}},
	}}}}}})
	want := "c / diff fixtures missing words of the reference (2):\n  d: 2: two three\n  a: 1: one\n\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}
