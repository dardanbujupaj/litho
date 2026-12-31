package mutations

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestTokenMatcherFindsWhatASearchForEachFinds compares the matcher with a search
// for each token, in texts of a few characters that the tokens share.
func TestTokenMatcherFindsWhatASearchForEachFinds(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(8, 8))
	pieces := []string{"a", "b", "ab", "é", "下", "😀", "😁", "\x00", "\xff", "\uFFFD", "\uD7FF"}
	spell := func(most int) string {
		var b strings.Builder
		for range 1 + r.IntN(most) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		return b.String()
	}
	plain, wide := 0, 0
	for range 5000 {
		var tokens []string
		for range 1 + r.IntN(12) {
			tokens = append(tokens, spell(5))
		}
		m := newTokenMatcher(tokens)
		var data []byte
		for range r.IntN(5) {
			s := spell(8)
			if r.IntN(2) == 0 {
				s = tokens[r.IntN(len(tokens))]
			}
			switch r.IntN(6) {
			case 0:
				data = append(data, utf16Bytes(s, false)...)
			case 1:
				data = append(data, utf16Bytes(s, true)...)
			case 2:
				// Half a character between two others.
				wide := utf16Bytes(s, false)
				data = append(data, slices.Insert(wide, 2*r.IntN(len(wide)/2), 0xD8, 0x3D)...)
			case 3:
				data = append(data, byte(r.IntN(256)))
			default:
				data = append(data, s...)
			}
		}
		slices.Sort(tokens)
		tokens = slices.Compact(tokens)
		var want, wantWide, got, gotWide []string
		for _, tok := range tokens {
			if bytes.Contains(data, []byte(tok)) {
				want = append(want, tok)
			}
			if len(utf16.Encode([]rune(tok))) >= minWideTokenUnits && !strings.Contains(tok, "\xff") &&
				(bytes.Contains(data, utf16Bytes(tok, false)) || bytes.Contains(data, utf16Bytes(tok, true))) {
				wantWide = append(wantWide, tok)
			}
		}
		matchTokens(m, data, func(tok string) { got = append(got, tok) })
		m.matchWide(data, func(tok string) { gotWide = append(gotWide, tok) })
		slices.Sort(got)
		slices.Sort(gotWide)
		if !slices.Equal(got, want) || !slices.Equal(gotWide, wantWide) {
			t.Fatalf("tokens %q in %q: found %q and in UTF-16 %q, want %q and %q", tokens, data, got, gotWide, want, wantWide)
		}
		plain, wide = plain+len(want), wide+len(wantWide)
	}
	if plain < 500 || wide < 500 {
		t.Errorf("%d tokens found, %d in UTF-16, want more to compare", plain, wide)
	}
}

// TestScanCostsNoMoreForMoreTokens looks for as many tokens as a page holds
// words in as large a document, and for tokens that each begin or end the
// others.
func TestScanCostsNoMoreForMoreTokens(t *testing.T) {
	const n = 20_000
	words := make([]string, n)
	for i := range words {
		words[i] = "word" + strings.Repeat(string(rune('a'+i%26)), 3) + string(rune('a'+i/26%26)) + string(rune('a'+i/676%26)) + string(rune('a'+i/17576))
	}
	runs := make([]string, 1000)
	for i := range runs {
		runs[i] = strings.Repeat("a", i+3)
	}
	for name, c := range map[string]struct {
		tokens []string
		text   string
		want   int
	}{
		"words":                       {words, strings.Repeat("no such thing here, ", 100_000) + strings.Join(words[n/2:], " "), n / 2},
		"tokens that hold each other": {runs, strings.Repeat(strings.Repeat("a", 990)+"b", 2000), 988},
	} {
		t.Run(name, func(t *testing.T) {
			doc, _, alloc := bakeDoc(t, samePageTextPDF("BT /F1 12 Tf ("+c.text+") Tj ET"))
			start := time.Now()
			result, err := ScanOutputForTokens(t.Context(), alloc, doc, c.tokens)
			if err != nil || len(result.Hits) != c.want {
				t.Errorf("%d hits, %v, want %d", len(result.Hits), err, c.want)
			}
			if took := time.Since(start); took > testlimit.Duration(2*time.Second) {
				t.Errorf("scanned in %v", took)
			}
		})
	}
}
