package email

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// addresses returns the mailboxes of values, the values of an address field
// (RFC 5322, 3.4). A group gives its members, or its name when it has none.
// What does not read as an address is a name alone.
func (r *reading) addresses(values []string) []Address {
	var out []Address
	for _, v := range values {
		out = append(out, r.addressList(v)...)
		if len(out) > maxAddresses {
			r.warn(warn.LimitReached, warn.Omitted, "an address field lists more than %d addresses: the rest is left out", maxAddresses)
			return out[:maxAddresses]
		}
	}
	return out
}

// addressList reads one address field. The names stay as the message wrote
// them, encoded words included, until an address is whole: an encoded name
// may hold a comma.
func (r *reading) addressList(s string) []Address {
	var out []Address
	var text, comment strings.Builder
	mail := ""
	members := -1 // of the open group, -1 outside one
	group := ""
	add := func() {
		name := clean(r.decodeWords(trimSingleQuotes(text.String())))
		note := clean(r.decodeWords(comment.String()))
		text.Reset()
		comment.Reset()
		a := Address{Name: name, Email: clean(r.rawText(mail))}
		mail = ""
		if a.Email == "" && strings.Contains(name, "@") && !strings.Contains(name, " ") {
			a = Address{Name: note, Email: name}
		}
		if a == (Address{}) {
			return
		}
		// "Doe, John <j@example.com>" without its quotes is one mailbox.
		if n := len(out); n > 0 && a.Name != "" && a.Email != "" && members <= 0 && out[n-1].Email == "" && out[n-1].Name != "" {
			out[n-1] = Address{Name: out[n-1].Name + ", " + a.Name, Email: a.Email}
			return
		}
		out = append(out, a)
		if members >= 0 {
			members++
		}
	}
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '"':
			v, rest, _ := quoted(s[i:])
			text.WriteString(v)
			i = len(s) - len(rest)
		case '(':
			n := commentEnd(s[i:])
			comment.WriteString(strings.TrimSuffix(s[i+1:i+n], ")"))
			i += n
		case '<':
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				end = len(s) - i
			}
			mail = s[i+1 : i+end]
			// RFC 5322, 4.4: an obsolete route precedes the mailbox.
			if at := strings.LastIndexByte(mail, ':'); at >= 0 && strings.HasPrefix(mail, "@") {
				mail = mail[at+1:]
			}
			i = min(i+end+1, len(s))
		case ',':
			add()
			i++
		case ';':
			// The end of a group, or the separator Outlook writes.
			add()
			if members == 0 && group != "" {
				out = append(out, Address{Name: group})
			}
			members, group = -1, ""
			i++
		case ':':
			if members < 0 && !strings.Contains(text.String(), "@") {
				group = clean(r.decodeWords(text.String()))
				text.Reset()
				members = 0
			} else {
				text.WriteByte(c)
			}
			i++
		case '=':
			if _, _, n, ok := encodedWord(s[i:]); ok {
				text.WriteString(s[i : i+n])
				i += n
				continue
			}
			text.WriteByte(c)
			i++
		default:
			text.WriteByte(c)
			i++
		}
	}
	add()
	if members == 0 && group != "" {
		out = append(out, Address{Name: group})
	}
	return out
}

// trimSingleQuotes trims the single quotes some applications put around a name.
func trimSingleQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1]
	}
	return s
}

// commentEnd returns the length of the comment s starts with, its nested
// comments included (RFC 5322, 3.2.2).
func commentEnd(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}
