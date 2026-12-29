package lexer

// internSlots is the number of texts [Lexer.WithInterning] remembers. A
// power of two, so a text's slot is its hash masked.
const internSlots = 256

// maxInternedLen is the longest text [Lexer.WithInterning] remembers. The
// operators, numbers, resource names and strings a content stream repeats are
// short; a longer text is copied for its token as it is without interning.
const maxInternedLen = 32

// WithInterning has the lexer hand out one copy of each short keyword, number,
// name and string it reads again and again, rather than a new copy for each token:
// it remembers the last text read into each of [internSlots] slots, chosen by
// a hash of the text, and returns the remembered copy when the bytes read
// match it. A token's text is the same either way. Interning costs a table of
// [internSlots] strings, which pays for itself on a stream that repeats its
// operators and operands, as a content stream does, and not on one object.
func (l *Lexer) WithInterning() *Lexer {
	l.interned = new([internSlots]string)
	return l
}

// text returns b as a string: the copy the lexer remembers for those bytes,
// under [Lexer.WithInterning], or a new one.
func (l *Lexer) text(b []byte) string {
	// Go converts a single byte without allocating, so remembering one saves
	// nothing and would evict a longer text from its slot.
	if l.interned == nil || len(b) <= 1 || len(b) > maxInternedLen {
		return string(b)
	}
	slot := &l.interned[TextHash(b)&(internSlots-1)]
	if *slot == string(b) {
		return *slot
	}
	*slot = string(b)
	return *slot
}

// TextHash returns the 32-bit FNV-1a hash of text, a token's text or its bytes.
// It chooses the slot of a text in a table of remembered ones, such as the one
// [Lexer.WithInterning] costs.
func TextHash[T string | []byte](text T) uint32 {
	h := uint32(2166136261)
	for i := range len(text) {
		h ^= uint32(text[i])
		h *= 16777619
	}
	return h
}
