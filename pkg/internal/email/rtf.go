package email

import (
	"bytes"
	"encoding/binary"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/rtf"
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
func decompressRTF(b []byte, limit int64) (text []byte, ok bool) {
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
	// pictures is set for a text that holds one.
	pictures bool
}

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
	font     int
	pictures bool
	groups   []rtfGroup
	text     rtf.Text
	out      strings.Builder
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
// formatting is read: that of a text written as rich text is for the
// converter of [Section.RTF]. Groups nested past
// [models.Limits.MaxConvertDepth] fail.
func (r *reading) readRTF(src []byte) (richText, error) {
	if !bytes.HasPrefix(src, []byte(rtf.Signature)) {
		return richText{}, nil
	}
	x := &rtfReader{reading: r, source: rtfOwn, charset: rtf.DefaultCharset, fonts: map[int]string{}, groups: []rtfGroup{{fallback: 1}}}
	x.text = rtf.Text{Decode: r.decodeCharset, Write: func(s string) { x.out.WriteString(s) }}
	lex := rtf.NewLexer(bytes.NewReader(src))
	// starts is set between a "{" and what follows it, star after "\*".
	starts, star := false, false
	for i := 0; ; i++ {
		if i&0xFFF == 0 {
			if err := r.ctx.Err(); err != nil {
				return richText{}, err
			}
		}
		t, ok, err := lex.Next()
		if err != nil {
			return richText{}, err
		}
		if !ok {
			break
		}
		if t.Kind == rtf.Symbol && t.Symbol == '*' {
			star = starts
			continue
		}
		first, starred := starts, star
		starts, star = t.Kind == rtf.Open, false
		switch t.Kind {
		case rtf.Open:
			if err := r.admit(len(x.groups) - 1); err != nil {
				return richText{}, err
			}
			x.open()
		case rtf.Close:
			x.close()
		case rtf.Data:
			x.bytes(t.Bytes)
		case rtf.Symbol:
			x.symbol(t.Symbol)
		case rtf.Word:
			x.word(t.Word, t.Value, t.Number, first, starred)
		case rtf.Binary:
		}
	}
	x.text.Flush()
	return richText{source: x.source, text: x.out.String(), pictures: x.pictures}, nil
}

func (x *rtfReader) group() *rtfGroup { return &x.groups[len(x.groups)-1] }

func (x *rtfReader) open() {
	x.text.Boundary()
	x.groups = append(x.groups, *x.group())
}

func (x *rtfReader) close() {
	x.text.Boundary()
	if len(x.groups) > 1 {
		x.groups = x.groups[:len(x.groups)-1]
	}
}

func (x *rtfReader) symbol(c byte) {
	switch c {
	case '\\', '{', '}':
		x.bytes([]byte{c})
	case '~':
		x.character("", "&nbsp;", "\u00A0")
	case '_':
		x.character("", "&#8209;", "\u2011")
	case '-':
		x.character("", "&shy;", "\u00AD")
	case '\r', '\n':
		x.character("", "\r\n", "\r\n")
	}
}

// word reads a control word with its value. starts says that it is the first
// of its group, star that "\*" is before it.
func (x *rtfReader) word(word string, value int, number, starts, star bool) {
	g := x.group()
	if s, ok := rtfCharacters[word]; ok {
		x.character(word, s, s)
		return
	}
	x.pictures = x.pictures || word == "pict"
	if starts && (star || rtfHidden[word]) {
		g.tag = star && word == "htmltag"
		g.skip = !g.tag
		g.fonts = word == "fonttbl"
		return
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
			x.charset = rtf.DefaultCharset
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
		g.fallback = rtf.Fallback(value)
	case "u":
		if x.shows() {
			x.text.Unicode(value, g.fallback)
		} else {
			x.text.Pass(g.fallback)
		}
	}
}

// maxRTFFonts caps the fonts of a rich text whose charset is kept. Anti-DoS
// guard, not spec-mandated: Outlook writes one for each font a message
// names.
const maxRTFFonts = 10_000

// shows reports that the text read belongs to the document.
func (x *rtfReader) shows() bool {
	g := x.group()
	return !g.skip && (g.tag || !g.hidden || x.source != rtfFromHTML)
}

// bytes adds text in the charset of the current font. The charset of a
// piece of HTML is the document's.
func (x *rtfReader) bytes(b []byte) {
	if !x.shows() {
		x.text.Drop(b)
		return
	}
	g := x.group()
	charset := x.charset
	if !g.tag && g.charset != "" {
		charset = g.charset
	}
	x.text.Bytes(b, charset)
}

// character adds a character the control word stands for, "" for a symbol,
// written as html in an HTML document.
func (x *rtfReader) character(word, html, plain string) {
	if x.text.Stands(word) || !x.shows() {
		return
	}
	if x.source == rtfFromHTML {
		plain = html
	}
	x.text.Character(plain)
}

// fontCharset returns the charset of an \fcharset value, "" for the
// document's, which a symbol font's text is read in.
func fontCharset(v int) string {
	if c := rtf.FontCharset(v); c != rtf.SymbolCharset {
		return c
	}
	return ""
}
