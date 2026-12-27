package email

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// rtfDictionary is what the dictionary of compressed rich text holds before
// its first byte (MS-OXRTFCP, 2.1.2.1).
const rtfDictionary = `{\rtf1\ansi\mac\deff0\deftab720{\fonttbl;}{\f0\fnil \froman \fswiss \fmodern \fscript \fdecor MS Sans SerifSymbolArialTimes New RomanCourier{\colortbl\red0\green0\blue0` + "\r\n" + `\par \pard\plain\f0\fs20\b\i\u\tab\tx`

// The kinds of a PidTagRtfCompressed value (MS-OXRTFCP, 2.1.3.1.1).
const (
	rtfCompressed   = "LZFu"
	rtfUncompressed = "MELA"
)

// decompressRTF returns the rich text of a PidTagRtfCompressed value
// (MS-OXRTFCP, 3.1), at most limit bytes and one more, which tells the
// caller of the excess. ok is false for a value cut short, whose start is
// returned.
func decompressRTF(b []byte, limit int64) (rtf []byte, ok bool) {
	if len(b) < 16 {
		return nil, false
	}
	size, kind := int64(binary.LittleEndian.Uint32(b[4:])), string(b[8:12])
	b = b[16:]
	switch kind {
	case rtfUncompressed:
		n := min(int64(len(b)), size)
		return b[:n], n == size
	case rtfCompressed:
	default:
		return nil, false
	}
	var dict [4096]byte
	for i := range dict {
		dict[i] = ' '
	}
	at := copy(dict[:], rtfDictionary)
	out := make([]byte, 0, min(size, limit, int64(len(b))*4))
	put := func(c byte) {
		out = append(out, c)
		dict[at] = c
		at = (at + 1) % len(dict)
	}
	for len(b) > 0 {
		control := b[0]
		b = b[1:]
		for bit := range 8 {
			if int64(len(out)) > limit {
				return out, true
			}
			if control>>bit&1 == 0 {
				if len(b) == 0 {
					return out, false
				}
				put(b[0])
				b = b[1:]
				continue
			}
			if len(b) < 2 {
				return out, false
			}
			// A reference is a place of 12 bits in the dictionary and a length
			// of 4, less 2; one to the place written next ends the text.
			ref := int(b[0])<<8 | int(b[1])
			b = b[2:]
			from := ref >> 4
			if from == at {
				return out, true
			}
			for i := range ref&0xF + 2 {
				put(dict[(from+i)%len(dict)])
			}
		}
	}
	return out, false
}

// rtfSource is what a rich text was made from.
type rtfSource int

const (
	// rtfOwn is a text written as rich text.
	rtfOwn rtfSource = iota + 1
	// rtfFromHTML holds the HTML document it was made from, rtfFromText the
	// plain text (MS-OXRTFEX, 2.1.1).
	rtfFromHTML
	rtfFromText
)

// richText is the text a rich text holds: an HTML document for rtfFromHTML.
type richText struct {
	source rtfSource
	text   string
}

// rtfDefaultCharset is the charset of a rich text that names none, what its
// \ansi stands for.
const rtfDefaultCharset = "windows-1252"

// maxRTFGroups caps how deep the groups of a rich text nest: those past it
// are read as part of the one they are in. Anti-DoS guard, not
// spec-mandated: Word refuses a text a few hundred deep.
const maxRTFGroups = 1000

// rtfGroup is the state a group of a rich text restores when it ends.
type rtfGroup struct {
	// skip leaves the text of a destination out.
	skip bool
	// hidden is the \htmlrtf state: what it covers is for rich text readers
	// alone.
	hidden bool
	// tag marks an \*\htmltag destination, a piece of the HTML as it was.
	tag bool
	// fonts marks the font table.
	fonts bool
	// charset is that of the current font, "" for the document's.
	charset string
	// fallback is how many characters stand after a \u for readers without
	// Unicode (\uc).
	fallback int
}

// rtfReader takes the text out of a rich text.
type rtfReader struct {
	*reading
	source  rtfSource
	charset string
	fonts   map[int]string
	// font is the font table entry being read.
	font   int
	groups []rtfGroup
	// deeper counts the groups open past maxRTFGroups.
	deeper int
	// starts is set between a "{" and what follows it, star after "\*".
	starts, star bool
	// drop counts the characters left to skip after a \u.
	drop int
	// high is the first half of a pair of \u, 0 for none.
	high rune
	// run holds bytes of runCharset not decoded yet.
	run        []byte
	runCharset string
	out        strings.Builder
}

// rtfHidden are the destinations whose text is not the document's.
var rtfHidden = map[string]bool{
	"fonttbl": true, "colortbl": true, "stylesheet": true, "info": true, "pict": true, "object": true, "pntext": true,
	"header": true, "headerl": true, "headerr": true, "headerf": true, "footer": true, "footerl": true, "footerr": true, "footerf": true,
	"footnote": true, "listtable": true, "listoverridetable": true, "fldinst": true, "filetbl": true, "revtbl": true, "nonshppict": true,
}

// rtfCharacters are the control words that stand for a character.
var rtfCharacters = map[string]string{
	"par": "\r\n", "line": "\r\n", "sect": "\r\n", "page": "\r\n", "row": "\r\n", "tab": "\t", "cell": "\t",
	"lquote": "‘", "rquote": "’", "ldblquote": "“", "rdblquote": "”",
	"bullet": "•", "endash": "–", "emdash": "—", "enspace": "\u2002", "emspace": "\u2003", "qmspace": "\u2005",
}

// readRTF returns the text of src, or the HTML document it was made from
// (MS-OXRTFEX, 2.2.3 and 3.1.1): the pieces of HTML its \*\htmltag
// destinations hold, and the text outside those not under \htmlrtf. No
// formatting is read.
func (r *reading) readRTF(src []byte) (richText, error) {
	x := &rtfReader{reading: r, source: rtfOwn, charset: rtfDefaultCharset, fonts: map[int]string{}, groups: []rtfGroup{{fallback: 1}}}
	if !bytes.HasPrefix(src, []byte(`{\rtf`)) {
		return richText{}, nil
	}
	for i := 0; len(src) > 0; i++ {
		if i&0xFFF == 0 {
			if err := r.ctx.Err(); err != nil {
				return richText{}, err
			}
		}
		switch c := src[0]; c {
		case '{':
			x.open()
			src = src[1:]
		case '}':
			x.close()
			src = src[1:]
		case '\\':
			src = x.control(src[1:])
		case '\r', '\n', 0:
			src = src[1:]
		default:
			n := bytes.IndexAny(src, "{}\\\r\n\x00")
			if n < 0 {
				n = len(src)
			}
			x.bytes(src[:n])
			src = src[n:]
		}
	}
	x.flush()
	return richText{source: x.source, text: x.out.String()}, nil
}

func (x *rtfReader) group() *rtfGroup { return &x.groups[len(x.groups)-1] }

func (x *rtfReader) open() {
	if len(x.groups) > maxRTFGroups {
		x.deeper++
		return
	}
	x.groups = append(x.groups, *x.group())
	x.starts, x.star, x.drop = true, false, 0
}

func (x *rtfReader) close() {
	x.starts, x.star, x.drop = false, false, 0
	if x.deeper > 0 {
		x.deeper--
		return
	}
	if len(x.groups) > 1 {
		x.groups = x.groups[:len(x.groups)-1]
	}
}

// control reads the control word or symbol that starts src, its backslash
// before it, and returns what follows.
func (x *rtfReader) control(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	c := src[0]
	if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
		return x.symbol(c, src[1:])
	}
	n := 0
	for n < len(src) && n < 32 && (src[n] >= 'a' && src[n] <= 'z' || src[n] >= 'A' && src[n] <= 'Z') {
		n++
	}
	word := string(src[:n])
	src = src[n:]
	n = 0
	if len(src) > 0 && src[0] == '-' {
		n = 1
	}
	for n < len(src) && n < 11 && src[n] >= '0' && src[n] <= '9' {
		n++
	}
	value, err := intconv.Atoi32(string(src[:n]))
	number := err == nil
	src = src[n:]
	if len(src) > 0 && src[0] == ' ' {
		src = src[1:]
	}
	starts, star := x.starts, x.star
	x.starts, x.star = false, false
	return x.word(word, value, number, starts, star, src)
}

// symbol reads the control symbol c, src after it.
func (x *rtfReader) symbol(c byte, src []byte) []byte {
	if c == '*' {
		x.star = x.starts
		return src
	}
	x.starts, x.star = false, false
	switch c {
	case '\'':
		if len(src) < 2 {
			return nil
		}
		if hi, lo := hexDigit(src[0]), hexDigit(src[1]); hi >= 0 && lo >= 0 {
			x.bytes([]byte{hexByte(hi, lo)})
		}
		return src[2:]
	case '\\', '{', '}':
		x.bytes([]byte{c})
	case '~':
		x.character("&nbsp;", "\u00A0")
	case '_':
		x.character("&#8209;", "\u2011")
	case '-':
		x.character("&shy;", "\u00AD")
	case '\r', '\n':
		x.character("\r\n", "\r\n")
	}
	return src
}

// word reads a control word with its value, src after it. starts says that
// it is the first of its group, star that "\*" is before it.
func (x *rtfReader) word(word string, value int, number, starts, star bool, src []byte) []byte {
	g := x.group()
	if s, ok := rtfCharacters[word]; ok {
		x.character(s, s)
		return src
	}
	if starts && (star || rtfHidden[word]) && x.deeper == 0 {
		g.tag = star && word == "htmltag"
		g.skip = !g.tag
		g.fonts = word == "fonttbl"
		return src
	}
	switch word {
	case "fromhtml":
		// 2.1.1.1: before any text.
		if x.source == rtfOwn && x.out.Len() == 0 {
			x.source = rtfFromHTML
		}
	case "fromtext":
		if x.source == rtfOwn && x.out.Len() == 0 {
			x.source = rtfFromText
		}
	case "htmlrtf":
		g.hidden = !number || value != 0
	case "ansicpg":
		if x.charset = codepageCharset(uint32(max(value, 0))); x.charset == "" { //nolint:gosec // 32 bits, not negative
			x.charset = rtfDefaultCharset
		}
	case "f":
		if g.fonts {
			x.font = value
		} else {
			g.charset = x.fonts[value]
		}
	case "plain":
		g.charset = ""
	case "fcharset":
		if g.fonts && len(x.fonts) < maxRTFFonts {
			x.fonts[x.font] = fontCharset(value)
		}
	case "uc":
		g.fallback = min(max(value, 0), 16)
	case "u":
		x.unicode(value)
		x.drop = g.fallback
	case "bin":
		return src[min(max(value, 0), len(src)):]
	}
	return src
}

// maxRTFFonts caps the fonts of a rich text whose charset is kept. Anti-DoS
// guard, not spec-mandated: Outlook writes one for each font a message
// names.
const maxRTFFonts = 10_000

// unicode adds the character of a \u control: a unit of UTF-16, negative
// past 32,767.
func (x *rtfReader) unicode(v int) {
	c := rune(v & 0xFFFF)
	switch {
	case c >= 0xD800 && c < 0xDC00:
		x.high = c
		return
	case c >= 0xDC00 && c < 0xE000:
		c = utf16.DecodeRune(x.high, c)
	}
	x.high = 0
	if c != 0 {
		x.write(string(c))
	}
}

// shows reports that the text read belongs to the document.
func (x *rtfReader) shows() bool {
	g := x.group()
	return !g.skip && (g.tag || !g.hidden || x.source != rtfFromHTML)
}

// bytes adds text in the charset of the current font. The charset of a
// piece of HTML is the document's.
func (x *rtfReader) bytes(b []byte) {
	x.starts, x.star = false, false
	if x.drop > 0 {
		n := min(x.drop, len(b))
		x.drop -= n
		b = b[n:]
	}
	if len(b) == 0 || !x.shows() {
		return
	}
	g := x.group()
	charset := x.charset
	if !g.tag && g.charset != "" {
		charset = g.charset
	}
	if charset != x.runCharset {
		x.flush()
		x.runCharset = charset
	}
	x.run = append(x.run, b...)
}

// character adds a character a control stands for, written as html in an
// HTML document.
func (x *rtfReader) character(html, plain string) {
	x.starts, x.star = false, false
	if x.drop > 0 {
		x.drop--
		return
	}
	if x.source == rtfFromHTML {
		plain = html
	}
	x.write(plain)
}

func (x *rtfReader) write(s string) {
	if x.shows() {
		x.flush()
		x.out.WriteString(s)
	}
}

// flush decodes the bytes met since the last character of another charset.
func (x *rtfReader) flush() {
	if len(x.run) > 0 {
		x.out.WriteString(x.decodeCharset(x.run, x.runCharset))
		x.run = x.run[:0]
	}
}

// fontCharset returns the charset of an \fcharset value, "" for the
// document's.
func fontCharset(v int) string {
	switch v {
	case 77:
		return "macintosh"
	case 128:
		return "shift_jis"
	case 129:
		return "euc-kr"
	case 134:
		return "gbk"
	case 136:
		return "big5"
	case 161:
		return "windows-1253"
	case 162:
		return "windows-1254"
	case 163:
		return "windows-1258"
	case 177:
		return "windows-1255"
	case 178:
		return "windows-1256"
	case 186:
		return "windows-1257"
	case 204:
		return "windows-1251"
	case 222:
		return "windows-874"
	case 238:
		return "windows-1250"
	}
	return ""
}
