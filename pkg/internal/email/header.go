package email

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// header is the header of a message or a part: its fields' raw values by
// lowercase name, unfolded, the first of each name first.
type header map[string][]string

// get returns the first value of the field name, a lowercase name.
func (h header) get(name string) string {
	if v := h[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// line returns the first line of data without its end, CR LF, LF or CR, and
// what follows it.
func line(data []byte) (l, rest []byte) {
	i := bytes.IndexAny(data, "\r\n")
	if i < 0 {
		return data, nil
	}
	n := 1
	if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
		n = 2
	}
	return data[:i], data[i+n:]
}

// fieldName returns the name of the field l starts, in lowercase, and its
// value; false for a line that starts none (RFC 5322, 2.2). Space before the
// colon is obsolete and read (4.5).
func fieldName(l []byte) (name, value string, ok bool) {
	i := bytes.IndexByte(l, ':')
	if i <= 0 {
		return "", "", false
	}
	n := bytes.TrimRight(l[:i], " \t")
	if len(n) == 0 {
		return "", "", false
	}
	for _, c := range n {
		if c <= ' ' || c >= 0x7F {
			return "", "", false
		}
	}
	return strings.ToLower(string(n)), strings.TrimSpace(string(l[i+1:])), true
}

// splitHeader returns the header s starts with and the body after it.
//
// A line that is neither a field, nor the continuation of one, nor empty
// is a field's continuation whose space was lost when a field follows it,
// and the first line of the body otherwise.
func (r *reading) splitHeader(s span) (header, span) {
	h := header{}
	last := ""
	var value strings.Builder
	extend := func(l []byte) {
		value.WriteByte(' ')
		value.Write(bytes.TrimSpace(l))
	}
	end := func() {
		if last != "" {
			h[last] = append(h[last], value.String())
		}
		value.Reset()
	}
	defer end()
	for at := int64(0); at < s.n && r.failed == nil; {
		l, after := r.line(s, at, wholeLine)
		if len(bytes.TrimSpace(l)) == 0 {
			if len(l) == 0 {
				return h, s.from(after)
			}
			at = after
			continue
		}
		if l[0] == ' ' || l[0] == '\t' {
			if !r.hold(len(l), headerCost, "a header") {
				break
			}
			extend(l)
			at = after
			continue
		}
		name, text, ok := fieldName(l)
		if !ok {
			next, _ := r.line(s, after, lineStart)
			_, _, follows := fieldName(next)
			if !follows || last == "" {
				r.warn(warn.PartMalformed, warn.Approximated, "a header ends without an empty line")
				return h, s.from(at)
			}
			l, _ = r.line(s, at, wholeLine)
			if !r.hold(len(l), headerCost, "a header") {
				break
			}
			extend(l)
			at = after
			continue
		}
		if !r.hold(1, fieldCost+int64(len(l))*headerCost, "a header") {
			break
		}
		end()
		value.WriteString(text)
		last = name
		at = after
	}
	return h, span{}
}

// decodeWords returns s, the value of an unstructured field or a phrase,
// with its encoded words decoded (RFC 2047) and its raw bytes read in UTF-8
// or the locale's encoding.
//
// Adjacent encoded words of one charset are decoded as one sequence of
// bytes: a mail application may cut a character between two of them.
func (r *reading) decodeWords(s string) string {
	var out strings.Builder
	var pending []byte
	charset := ""
	last := strings.LastIndex(s, "?=") + 2 // the end of the last encoded word
	flush := func() {
		if len(pending) > 0 {
			out.WriteString(r.decodeCharset(pending, charset))
		}
		pending = nil
	}
	for len(s) > 0 {
		i := strings.Index(s[:max(last, 0)], "=?")
		if i < 0 {
			break
		}
		cs, data, n, ok := encodedWord(s[i:last])
		if !ok {
			flush()
			out.WriteString(r.rawText(s[:i+2]))
			s, last = s[i+2:], last-i-2
			continue
		}
		// RFC 2047, 6.2: the space between two encoded words is not shown.
		if gap := s[:i]; pending == nil || strings.TrimSpace(gap) != "" {
			flush()
			out.WriteString(r.rawText(gap))
		}
		if !strings.EqualFold(cs, charset) {
			flush()
		}
		charset = cs
		pending = append(pending, data...)
		if pending == nil {
			pending = []byte{}
		}
		s, last = s[i+n:], last-i-n
	}
	flush()
	out.WriteString(r.rawText(s))
	return out.String()
}

// encodedWord reads the encoded word s starts with (RFC 2047, 2): its
// charset, its bytes and its length. Spaces in its text, which the standard
// forbids and mail applications write, are read. The caller ends s with the
// last "?=" it holds, so that a text full of starts is searched once.
func encodedWord(s string) (charset string, data []byte, n int, ok bool) {
	rest, ok := strings.CutPrefix(s, "=?")
	if !ok {
		return "", nil, 0, false
	}
	charset, rest, ok = strings.Cut(rest, "?")
	if !ok || charset == "" || len(charset) > 64 || len(rest) < 2 || rest[1] != '?' {
		return "", nil, 0, false
	}
	enc := rest[0] | 0x20
	if enc != 'q' && enc != 'b' {
		return "", nil, 0, false
	}
	text := rest[2:]
	end := strings.Index(text, "?=")
	if end < 0 {
		return "", nil, 0, false
	}
	text, after := text[:end], rest[2+end+2:]
	if enc == 'q' {
		data = decodeQuotedPrintable([]byte(strings.ReplaceAll(text, "_", " ")))
	} else {
		data = decodeBase64([]byte(text))
	}
	// RFC 2231, 5: a language may follow the charset.
	charset, _, _ = strings.Cut(charset, "*")
	return charset, data, len(s) - len(after), true
}

// rawText returns s with its bytes outside ASCII read in UTF-8, or in the
// locale's encoding.
func (r *reading) rawText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return r.decodeCharset([]byte(s), "")
}

// clean returns s as one line of text safe to show in a header: control and
// format characters that end a line, hide or reorder what surrounds them
// are dropped, and spaces collapse.
func clean(s string) string {
	s = strings.Map(func(c rune) rune {
		switch {
		case c == '\t' || c == '\n' || c == '\r' || c == '\u2028' || c == '\u2029':
			return ' '
		case unicode.IsControl(c), reorders(c), c == '\uFEFF':
			return -1
		}
		return c
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// reorders reports a character that changes the direction of the text after
// it (UAX #9, 2): in a name or a file name it makes one text read as
// another.
func reorders(c rune) bool {
	return c == '\u200E' || c == '\u200F' || c == '\u061C' || c >= '\u202A' && c <= '\u202E' || c >= '\u2066' && c <= '\u2069'
}

// mediaType is a Content-Type or a Content-Disposition value: its type, in
// lowercase, and its parameters by lowercase name.
type mediaType struct {
	value  string
	params map[string]string
}

// parseMediaType reads a Content-Type or Content-Disposition value (RFC
// 2045, 5.1; RFC 2183, 2), its parameters continued and encoded as RFC 2231
// or RFC 2047 encodes them. It takes unquoted values with spaces, missing
// quotes and repeated parameters, the first of which counts.
func (r *reading) parseMediaType(s string) mediaType {
	value, rest, _ := strings.Cut(s, ";")
	m := mediaType{value: strings.ToLower(strings.TrimSpace(value)), params: map[string]string{}}
	if i := strings.IndexAny(m.value, " \t"); i >= 0 {
		m.value = m.value[:i]
	}
	m.value = strings.Trim(m.value, `<>"'`)
	type piece struct {
		text    string
		encoded bool
	}
	pieces := map[string]map[int]piece{}
	for len(rest) > 0 {
		var name, v string
		name, v, rest = nextParam(rest)
		if name == "" {
			continue
		}
		name = strings.ToLower(name)
		base, index, encoded := continuation(name)
		if base == name {
			if _, ok := m.params[name]; !ok {
				m.params[name] = r.decodeWords(v)
			}
			continue
		}
		if pieces[base] == nil {
			pieces[base] = map[int]piece{}
		}
		if _, ok := pieces[base][index]; !ok {
			pieces[base][index] = piece{v, encoded}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pieces)) {
		ps := pieces[name]
		var data []byte
		charset := ""
		for i := 0; ; i++ {
			p, ok := ps[i]
			if !ok {
				break
			}
			if p.encoded && i == 0 {
				// RFC 2231, 4: charset'language'text.
				if q := strings.SplitN(p.text, "'", 3); len(q) == 3 {
					charset, p.text = q[0], q[2]
				}
			}
			if p.encoded {
				data = append(data, decodePercent(p.text)...)
			} else {
				data = append(data, p.text...)
			}
		}
		if len(data) > 0 {
			// The encoded form replaces the plain one a sender writes beside
			// it for old readers (RFC 5987, 3.2).
			m.params[name] = r.decodeCharset(data, charset)
		}
	}
	return m
}

// continuation reads a parameter name of RFC 2231: name*, name*N or name*N*.
func continuation(name string) (base string, index int, encoded bool) {
	i := strings.IndexByte(name, '*')
	if i <= 0 {
		return name, 0, false
	}
	base, rest := name[:i], name[i+1:]
	if rest == "" {
		return base, 0, true
	}
	rest, encoded = strings.CutSuffix(rest, "*")
	if len(rest) == 0 || len(rest) > 3 {
		return name, 0, false
	}
	for _, c := range []byte(rest) {
		if c < '0' || c > '9' {
			return name, 0, false
		}
		index = index*10 + int(c-'0')
	}
	return base, index, encoded
}

// nextParam reads the next name=value of a parameter list.
func nextParam(s string) (name, value, rest string) {
	s = strings.TrimLeft(s, "; \t")
	i := strings.IndexAny(s, "=;")
	if i < 0 {
		return "", "", ""
	}
	if s[i] == ';' {
		return "", "", s[i+1:]
	}
	name = strings.TrimSpace(s[:i])
	s = strings.TrimLeft(s[i+1:], " \t")
	if !strings.HasPrefix(s, `"`) {
		value, rest, _ = strings.Cut(s, ";")
		return name, strings.TrimSpace(value), rest
	}
	value, rest, closed := quoted(s)
	if !closed {
		// Without its closing quote the value ends where a plain one does.
		value, rest, _ = strings.Cut(s[1:], ";")
		return name, strings.TrimSpace(value), rest
	}
	_, rest, _ = strings.Cut(rest, ";")
	return name, value, rest
}

// quoted reads the quoted string s starts with (RFC 5322, 3.2.4). A backslash
// before a character that needs none is kept: applications write the
// paths of Windows so.
func quoted(s string) (value, rest string, closed bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return b.String(), s[i+1:], true
		case c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), "", false
}

// decodePercent decodes the %XX of an RFC 2231 value.
func decodePercent(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if hi, lo := hexDigit(s[i+1]), hexDigit(s[i+2]); hi >= 0 && lo >= 0 {
				out = append(out, hexByte(hi, lo))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return out
}
