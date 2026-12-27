package main

import (
	"strings"
	"unicode"
)

// scoreMissingWords counts the words of the reference that litho's PDF does
// not hold ([missingWords]), over the whole document: the text F1 averages
// over the pages and forgives a drop of [diffScoreTolerance], so a document
// of many words or many pages can lose a row of a table without moving it. A
// cost ([costScores]): any rise is a regression. A fixture litho could not
// convert, or one longer than [maxDiffPages], records none.
const scoreMissingWords = "missing_words"

// maxListedWords bounds the missing words a verdict lists: the count is
// whole.
const maxListedWords = 50

// maxJoinedSearch bounds the bytes [missingWords] reads to look for words
// parted at other places: past it, two texts that share so little are not a
// matter of spacing.
const maxJoinedSearch = 1 << 30

// missingWords returns the words of golden that got lacks, in golden's
// order, a word counted as often as golden holds it. A word is a token of
// [textTokens] with only its letters, digits and marks, so the length of a
// dot leader and a quotation mark count for nothing.
//
// Two extractors part the same text at other places: "Index20" against
// "Index 20". So a word with no equal is looked for in the words of got with
// no equal in golden, joined in their order without the spaces, each stretch
// used once.
func missingWords(golden, got string) []string {
	want, have := letterTokens(golden), letterTokens(got)
	unmet, spare := withoutEqual(want, have), withoutEqual(have, want)
	joined := strings.Join(spare, "")
	if len(unmet)*len(joined) > maxJoinedSearch {
		return unmet
	}
	var out []string
	for _, w := range unmet {
		i := strings.Index(joined, w)
		if i < 0 {
			out = append(out, w)
			continue
		}
		joined = joined[:i] + "\x00" + joined[i+len(w):]
	}
	return out
}

// letterTokens returns the tokens of s ([textTokens]) without their
// punctuation and symbols, those of nothing else left out.
func letterTokens(s string) []string {
	tokens := textTokens(s)
	out := tokens[:0]
	for _, t := range tokens {
		t = strings.Map(func(r rune) rune {
			if unicode.In(r, unicode.L, unicode.N, unicode.M) {
				return r
			}
			return -1
		}, t)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// withoutEqual returns the tokens of a that b has no equal left for, in a's
// order: a token b holds n times meets the first n of a's.
func withoutEqual(a, b []string) []string {
	left := make(map[string]int, len(b))
	for _, t := range b {
		left[t]++
	}
	var out []string
	for _, t := range a {
		if left[t] > 0 {
			left[t]--
			continue
		}
		out = append(out, t)
	}
	return out
}
