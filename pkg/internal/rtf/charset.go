package rtf

import (
	"strconv"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
)

// DefaultCharset is the charset of a source that names none, what \ansi
// stands for.
const DefaultCharset = "windows-1252"

// SymbolCharset is what [FontCharset] returns for a symbol font, whose
// bytes are glyph codes.
const SymbolCharset = "x-symbol"

// FontCharset returns the charset of an \fcharset value (RTF 1.9.1, Font
// Table), "" for the document's.
func FontCharset(v int) string {
	switch v {
	case 2:
		return SymbolCharset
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
	case 178, 179, 180:
		return "windows-1256"
	case 186:
		return "windows-1257"
	case 204:
		return "windows-1251"
	case 222:
		return "windows-874"
	case 238:
		return "windows-1250"
	case 254:
		return "cp437"
	case 255:
		return "cp850"
	}
	return ""
}

// CodepageCharset returns the charset of an \ansicpg or \cpg value, "" for
// one that is not known.
func CodepageCharset(cp int) string {
	switch cp {
	case 437, 850, 852, 855, 858, 860, 862, 863, 865, 866:
		return "cp" + strconv.Itoa(cp)
	case 932:
		return "shift_jis"
	case 936:
		return "gbk"
	case 949:
		return "euc-kr"
	case 950:
		return "big5"
	case 10000:
		return "macintosh"
	case 54936:
		return "gb18030"
	case 65001:
		return "utf-8"
	case 874:
		return "windows-874"
	}
	if cp >= 1250 && cp <= 1258 {
		return "windows-" + strconv.Itoa(cp)
	}
	return ""
}

// dosCharsets are the charsets the WHATWG names no encoding for.
var dosCharsets = map[string]encoding.Encoding{
	"cp437": charmap.CodePage437, "cp850": charmap.CodePage850, "cp852": charmap.CodePage852, "cp855": charmap.CodePage855,
	"cp858": charmap.CodePage858, "cp860": charmap.CodePage860, "cp862": charmap.CodePage862, "cp863": charmap.CodePage863,
	"cp865": charmap.CodePage865, "cp866": charmap.CodePage866,
}

// Decode returns b, text of a charset [FontCharset] or [CodepageCharset]
// returns, as UTF-8. The codes of a symbol font are the private characters
// from U+F020 such a font maps them at.
func Decode(b []byte, charset string) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	switch {
	case charset == SymbolCharset:
		out := make([]rune, len(b))
		for i, c := range b {
			out[i] = rune(c)
			if c >= 0x20 {
				out[i] += 0xF000
			}
		}
		return string(out)
	case ascii:
		return string(b)
	}
	e := dosCharsets[charset]
	if e == nil {
		var err error
		if e, err = htmlindex.Get(charset); err != nil {
			e = charmap.Windows1252
		}
	}
	out, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}
