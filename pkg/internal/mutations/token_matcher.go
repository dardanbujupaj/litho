package mutations

import (
	"bytes"
	"encoding/binary"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
)

// tokenMatcher finds, in one pass over a text, which of any number of tokens it
// holds, wherever they overlap: the automaton of Aho and Corasick ("Efficient
// string matching", Communications of the ACM 18, 1975). A state is a beginning
// of a token, and the state reached at a byte is the longest one that ends
// there, so no byte is read again whatever the tokens share.
//
// States are numbered by length, those of one length in the order of their
// bytes, so what follows a state are the states from first of it to first of
// the next, in the order of their labels.
//
// Not safe for concurrent use.
type tokenMatcher struct {
	tokens []string // sorted, each once
	root   [256]int
	label  []byte // the last byte of each state
	first  []int  // the first state one byte longer, and one more at the end
	fail   []int  // the longest state that ends each, itself aside
	token  []int  // the token each state is, -1 for none
	// ends is the longest token that ends each state, as a state, 0 for none.
	ends []int
	// found holds the pass that last found each state a token: the tokens
	// that end one found are found too.
	found []uint64
	pass  uint64
	// starts marks the UTF-16 units that begin a token looked for in UTF-16, a
	// bit each, and zeroless reports such a token spelled with no zero byte.
	starts   [1 << 10]uint64
	zeroless bool
}

// tokenStateBytes is what a [tokenMatcher] holds for each byte of its tokens at
// the most.
const tokenStateBytes = 1 + 5*8

// newTokenMatcher returns a matcher of tokens, none of them empty.
func newTokenMatcher(tokens []string) *tokenMatcher {
	m := &tokenMatcher{tokens: slices.Compact(slices.Sorted(slices.Values(tokens)))}
	for _, tok := range m.tokens {
		if wideToken(tok) {
			wide := utf16Bytes(tok, false)
			unit := binary.BigEndian.Uint16(wide)
			m.starts[unit>>6] |= 1 << (unit & 63)
			m.zeroless = m.zeroless || !slices.Contains(wide, 0)
		}
	}
	// The tokens each state begins, from lo to hi, for the states of the
	// length reached.
	type span struct{ lo, hi int }
	level := []span{{0, len(m.tokens)}}
	m.add(0, 0)
	for depth, state := 0, 0; len(level) > 0; depth++ {
		var next []span
		for _, s := range level {
			m.first = append(m.first, len(m.label))
			m.ends[state] = m.ends[m.fail[state]]
			// The token the state is comes before those it begins.
			if s.lo < s.hi && len(m.tokens[s.lo]) == depth {
				m.token[state], m.ends[state] = s.lo, state
				s.lo++
			}
			for s.lo < s.hi {
				b, end := m.tokens[s.lo][depth], s.lo+1
				for end < s.hi && m.tokens[end][depth] == b {
					end++
				}
				next = append(next, span{s.lo, end})
				if state == 0 {
					m.root[b] = len(m.label)
					m.add(b, 0)
				} else {
					m.add(b, m.step(m.fail[state], b))
				}
				s.lo = end
			}
			state++
		}
		level = next
	}
	m.first = append(m.first, len(m.label))
	return m
}

// add makes the next state, of the label and the longest state that ends it.
func (m *tokenMatcher) add(label byte, fail int) {
	m.label, m.fail = append(m.label, label), append(m.fail, fail)
	m.token, m.ends, m.found = append(m.token, -1), append(m.ends, 0), append(m.found, 0)
}

// step returns the state after s at b.
func (m *tokenMatcher) step(s int, b byte) int {
	for s != 0 {
		from := m.first[s]
		if i, ok := slices.BinarySearch(m.label[from:m.first[s+1]], b); ok {
			return from + i
		}
		s = m.fail[s]
	}
	return m.root[b]
}

// report calls visit with each token that ends at state s and that this pass
// has not found yet.
func (m *tokenMatcher) report(s int, visit func(token string)) {
	for s = m.ends[s]; s != 0 && m.found[s] != m.pass; s = m.ends[m.fail[s]] {
		m.found[s] = m.pass
		visit(m.tokens[m.token[s]])
	}
}

// matchTokens calls visit once with each token of m that text holds.
func matchTokens[T string | []byte](m *tokenMatcher, text T, visit func(token string)) {
	m.pass++
	s := 0
	for i := range len(text) {
		if s = m.step(s, text[i]); m.ends[s] != 0 {
			m.report(s, visit)
		}
	}
}

// matchWide calls visit once with each token of [minWideTokenUnits] at the least
// that data holds in UTF-16, in either byte order, from any byte on.
func (m *tokenMatcher) matchWide(data []byte, visit func(token string)) {
	// A spelling that holds a zero byte cannot sit in data that holds none,
	// which spares most streams the passes.
	if !m.zeroless && bytes.IndexByte(data, 0) < 0 {
		return
	}
	m.pass++
	long := func(token string) {
		if wideToken(token) {
			visit(token)
		}
	}
	for from := range min(2, len(data)) {
		m.matchUnits(data[from:], 0, long)
		m.matchUnits(data[from:], 1, long)
	}
}

// matchUnits goes through data as UTF-16, the high byte of each unit its first, 0,
// or its second, 1, and calls visit with each token that ends at a character.
func (m *tokenMatcher) matchUnits(data []byte, highByte int, visit func(token string)) {
	s, high := 0, rune(0)
	var spelt [utf8.UTFMax]byte
	for i := 0; i+1 < len(data); i += 2 {
		unit := uint16(data[i+highByte])<<8 | uint16(data[i+1-highByte])
		if s == 0 && high == 0 && m.starts[unit>>6]&(1<<(unit&63)) == 0 {
			continue
		}
		r := rune(unit)
		if pair := utf16.DecodeRune(high, r); pair != utf8.RuneError {
			r = pair
		} else if high != 0 {
			s = 0 // half a character, which no token holds
		}
		if high = 0; utf16.IsSurrogate(r) {
			high = r
			continue
		}
		for _, b := range utf8.AppendRune(spelt[:0], r) {
			s = m.step(s, b)
		}
		if m.ends[s] != 0 {
			m.report(s, visit)
		}
	}
}

// wideToken reports a token whose UTF-16 spelling is looked for: one of
// [minWideTokenUnits] at the least.
func wideToken(token string) bool {
	units := 0
	for _, r := range token {
		units += utf16.RuneLen(r)
	}
	return units >= minWideTokenUnits && utf8.ValidString(token)
}
