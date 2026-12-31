package css

import (
	"strings"
	"unicode/utf8"
)

// tokenText returns the text of the value l, which parses to the same
// component values: its names escaped, its strings and URLs quoted (CSS
// Syntax 3, 9).
func tokenText(l []token) string {
	l = trimWS(l)
	if len(l) == 1 && l[0].typ == tIdent && plainName(l[0].value) {
		return l[0].value
	}
	var b strings.Builder
	writeTokens(&b, l)
	return b.String()
}

// textSize returns a bound of the length of [tokenText].
func textSize(l []token) int64 {
	n := int64(0)
	for i := range l {
		t := &l[i]
		n += 8 + 8*int64(len(t.value)) + int64(len(t.repr)) + textSize(t.children)
	}
	return n
}

func writeTokens(b *strings.Builder, l []token) {
	for i := range l {
		t := &l[i]
		if i > 0 && l[i-1].joins(t) {
			b.WriteByte(' ')
		}
		switch t.typ { //nolint:exhaustive // the other types write nothing
		case tIdent:
			writeName(b, t.value)
		case tAtKeyword:
			b.WriteByte('@')
			writeName(b, t.value)
		case tHash:
			b.WriteByte('#')
			writeRest(b, t.value)
		case tString:
			writeString(b, t.value)
		case tURL:
			b.WriteString("url(")
			writeString(b, t.value)
			b.WriteByte(')')
		case tDelim:
			b.WriteRune(t.delim)
			if t.delim == '\\' {
				// A reverse solidus stands alone before a newline.
				b.WriteByte('\n')
			}
		case tNumber:
			b.WriteString(t.repr)
		case tPercentage:
			b.WriteString(t.repr)
			b.WriteByte('%')
		case tDimension:
			b.WriteString(t.repr)
			if exponent(t.value) {
				writeEscape(b, t.value[0])
				writeRest(b, t.value[1:])
			} else {
				writeName(b, t.value)
			}
		case tWhitespace:
			if i == 0 || l[i-1].typ != tDelim || l[i-1].delim != '\\' {
				b.WriteByte(' ')
			}
		case tCDO:
			b.WriteString("<!--")
		case tCDC:
			b.WriteString("-->")
		case tRParen:
			b.WriteByte(')')
		case tRBracket:
			b.WriteByte(']')
		case tRBrace:
			b.WriteByte('}')
		case tColon:
			b.WriteByte(':')
		case tSemicolon:
			b.WriteByte(';')
		case tComma:
			b.WriteByte(',')
		case tFunction:
			writeName(b, t.value)
			b.WriteByte('(')
			writeTokens(b, t.children)
			b.WriteByte(')')
		case tLParen:
			writeBlock(b, '(', t.children, ')')
		case tLBracket:
			writeBlock(b, '[', t.children, ']')
		case tLBrace:
			writeBlock(b, '{', t.children, '}')
		}
	}
}

func writeBlock(b *strings.Builder, open byte, l []token, end byte) {
	b.WriteByte(open)
	writeTokens(b, l)
	b.WriteByte(end)
}

// joins reports whether the text of t and that of next, the token after it,
// would read as other tokens written side by side: a comment or a substitution
// is all that parts them, and a space takes its place (CSS Syntax 3, 9).
func (t *token) joins(next *token) bool {
	switch {
	case next.typ == tCDC:
		return t.typ != tWhitespace
	case t.typ == tDelim && next.typ == tDelim:
		return next.delim != '='
	case t.typ == tDelim:
		return next.wordLike() && strings.ContainsRune("#@+-.", t.delim)
	case !t.wordLike():
		return false
	case next.typ == tDelim:
		return next.delim == '%' || next.delim == '-' || next.delim == '\\'
	}
	return next.wordLike() || next.typ == tLParen && t.typ == tIdent
}

// wordLike reports a token whose text joins with that of the next one.
func (t *token) wordLike() bool {
	switch t.typ { //nolint:exhaustive // the other types end at a delimiter
	case tIdent, tAtKeyword, tHash, tNumber, tPercentage, tDimension, tFunction, tURL:
		return true
	}
	return false
}

// exponent reports a unit that starts as the exponent of a number does.
func exponent(unit string) bool {
	if unit == "" || unit[0]|0x20 != 'e' {
		return false
	}
	rest := strings.TrimPrefix(unit[1:], "-")
	return rest != "" && '0' <= rest[0] && rest[0] <= '9'
}

// plainName reports a name written as it is.
func plainName(s string) bool {
	for i := 0; i < len(s); i++ {
		digit := '0' <= s[i] && s[i] <= '9'
		if !nameByte(s[i]) || digit && (i == 0 || i == 1 && s[0] == '-') {
			return false
		}
	}
	return s != "" && s != "-"
}

// nameByte reports a byte a name holds as it is.
func nameByte(c byte) bool {
	return 'a' <= c|0x20 && c|0x20 <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c >= utf8.RuneSelf
}

const hexDigits = "0123456789abcdef"

func writeEscape(b *strings.Builder, c byte) {
	b.WriteByte('\\')
	if c >= 0x10 {
		b.WriteByte(hexDigits[c>>4])
	}
	b.WriteByte(hexDigits[c&15])
	b.WriteByte(' ')
}

// writeName writes the name s, the characters a name cannot hold escaped.
func writeName(b *strings.Builder, s string) {
	switch {
	case plainName(s):
		b.WriteString(s)
	case s != "":
		if c := s[0]; nameByte(c) && c != '-' && (c < '0' || c > '9') {
			b.WriteByte(c)
		} else {
			writeEscape(b, c)
		}
		writeRest(b, s[1:])
	}
}

// writeRest writes s, what follows the start of a name.
func writeRest(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		if nameByte(s[i]) {
			b.WriteByte(s[i])
		} else {
			writeEscape(b, s[i])
		}
	}
}

func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c == '"' || c == '\\' || c < 0x20 {
			writeEscape(b, c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}
