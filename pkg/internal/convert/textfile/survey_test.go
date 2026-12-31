package textfile

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSurvey_CountsEachByteOnce checks the counts of a survey against those of a
// loop over the whole text, whatever the pieces it is read in.
func TestSurvey_CountsEachByteOnce(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a test's samples
	samples := []string{"a", "B", " ", "\n", "\x00", "\x01", "é", "Ж", "漢", "😀", "\xff", "\xc3", "\xe6\xbc", "\x80", "\xf0\x9f"}
	for range 200 {
		var b strings.Builder
		common := samples[r.IntN(len(samples))]
		for range r.IntN(12_000) {
			if r.IntN(3) == 0 {
				b.WriteString(samples[r.IntN(len(samples))])
			} else {
				b.WriteString(common)
			}
		}
		text := b.String()
		var want, got survey
		for i := range len(text) {
			switch c := text[i]; {
			case c >= utf8.RuneSelf:
				want.high++
			case 'a' <= c|0x20 && c|0x20 <= 'z':
				want.letters++
			case c < ' ':
				want.low[i&1]++
				if c == 0 {
					want.zeros[i&1]++
				}
			}
		}
		for i, c := range text {
			if c == utf8.RuneError && !strings.HasPrefix(text[i:], "\uFFFD") {
				want.wrong++
			} else if c >= utf8.RuneSelf {
				want.chars++
			}
		}
		for rest := text; rest != ""; {
			n := min(len(rest), 1+r.IntN(1+r.IntN(20_000)))
			got.read([]byte(rest[:n]))
			rest = rest[n:]
		}
		if got.size != int64(len(text)) || got.high != want.high || got.letters != want.letters || got.low != want.low || got.zeros != want.zeros || got.chars != want.chars || got.invalid() != want.wrong {
			t.Fatalf("%d bytes of mostly %q: %+v, %d not UTF-8, want %+v", len(text), common, got, got.invalid(), want)
		}
	}
}

func BenchmarkSurvey(b *testing.B) {
	for name, line := range map[string]string{
		"ascii":    "The quick brown fox jumps over 13 lazy dogs, twice a day.\r\n",
		"french":   "L'été dernier, nous avons mangé des crêpes à la fête du village.\n",
		"cyrillic": "Съешь же ещё этих мягких французских булок, да выпей чаю.\n",
	} {
		data := []byte(strings.Repeat(line, 1<<20/len(line)))
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				var s survey
				for rest := data; len(rest) > 0; {
					n := min(len(rest), 32<<10)
					s.read(rest[:n])
					rest = rest[n:]
				}
			}
		})
	}
}
