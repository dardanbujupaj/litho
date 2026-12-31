package rtf

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// lex returns the tokens of src, one a word: a brace, \word=value, \symbol,
// text between quotes and the length of binary data.
func lex(t *testing.T, src string) string {
	t.Helper()
	l := NewLexer(strings.NewReader(src))
	var out []string
	for {
		tok, ok, err := l.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return strings.Join(out, " ")
		}
		switch tok.Kind {
		case Open:
			out = append(out, "{")
		case Close:
			out = append(out, "}")
		case Data:
			out = append(out, fmt.Sprintf("%q", tok.Bytes))
		case Symbol:
			out = append(out, `\`+string(rune(tok.Symbol)))
		case Binary:
			out = append(out, fmt.Sprintf("bin@%d+%d", tok.At, tok.Len))
		case Word:
			s := `\` + tok.Word
			if tok.Number {
				s += fmt.Sprintf("=%d", tok.Value)
			}
			out = append(out, s)
		}
	}
}

func TestLexer(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"words", `{\rtf1\b0 x\i y}`, `{ \rtf=1 \b=0 "x" \i "y" }`},
		{"negative number", `\u-10179?`, `\u=-10179 "?"`},
		{"hyphen after a word", `\b-x`, `\b "-x"`},
		{"hexadecimal", `a\'e9\'zzb`, `"a" "\xe9" "" "b"`},
		{"symbols", `\~\*\{`, `\~ \* \{`},
		{"line ends are no text", "a\r\nb", `"a" "b"`},
		{"binary data", `\bin3 }}}b`, `bin@6+3 "b"`},
		{"binary data past the end", `\bin999 abc`, `bin@8+3`},
		{"negative binary length", `\bin-5 abc`, `bin@7+0 "abc"`},
		{"long word", `\` + strings.Repeat("a", 40), `\` + strings.Repeat("a", 32) + ` "aaaaaaaa"`},
		{"number out of range", `\b99999999999 x`, `\b "x"`},
		{"number of thirteen digits", `\bliptag1234567890123 89`, `\bliptag "89"`},
		{"cut in a hexadecimal", `a\'e`, `"a"`},
		{"cut after a backslash", `a\`, `"a"`},
	} {
		if got := lex(t, tc.in); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestLexer_TextLongerThanItsBuffer(t *testing.T) {
	want := strings.Repeat("x", 3*lexerBuffer+7)
	l := NewLexer(strings.NewReader(want + "}"))
	var got strings.Builder
	for {
		tok, ok, err := l.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok || tok.Kind != Data {
			break
		}
		got.Write(tok.Bytes)
	}
	if got.String() != want {
		t.Errorf("%d bytes of text, want %d", got.Len(), len(want))
	}
}

// TestLexer_FailsOnAReadErrorThatWrapsTheEnd checks that a read that fails
// with an error wrapping io.EOF fails, in text, in a control word and in
// binary data, and does not pass for the end of the source.
func TestLexer_FailsOnAReadErrorThatWrapsTheEnd(t *testing.T) {
	cut := fmt.Errorf("the disk was removed: %w", io.EOF)
	for _, src := range []string{"{text", `\par`, `\bin9 abc`} {
		l := NewLexer(io.MultiReader(strings.NewReader(src), iotest.ErrReader(cut)))
		var err error
		for ok := true; ok && err == nil; {
			_, ok, err = l.Next()
		}
		if err != cut {
			t.Errorf("%s: error %v, want %v", src, err, cut)
		}
	}
}

func TestDataReader(t *testing.T) {
	src := "xx41 4\r\n2zz43}"
	got, err := io.ReadAll(DataReader(strings.NewReader(src), 2, int64(len(src)-1)))
	if err != nil || string(got) != "ABC" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestText(t *testing.T) {
	var out strings.Builder
	x := Text{Decode: Decode, Write: func(s string) { out.WriteString(s) }}
	x.Bytes([]byte{0x82}, "shift_jis")
	x.Bytes([]byte{0xA0}, "shift_jis") // one character in two pieces
	x.Unicode(-10179, 1)
	x.Bytes([]byte("?"), DefaultCharset)
	x.Unicode(-8704, 1)
	x.Bytes([]byte("?!"), DefaultCharset)
	x.Unicode(233, 2)
	x.Boundary()
	x.Bytes([]byte("ab"), DefaultCharset)
	x.Bytes([]byte{0xEF}, "windows-1251")
	x.Bytes([]byte("A"), SymbolCharset)
	x.Flush()
	if want := "あ😀!éabп\uF041"; out.String() != want {
		t.Errorf("%q, want %q", out.String(), want)
	}
}

// TestText_Stands checks what a control word after a \u is: a stand-in of its
// character, but for one that breaks the text.
func TestText_Stands(t *testing.T) {
	var x Text
	x.Write = func(string) {}
	for _, w := range []string{"b", "emdash", ""} {
		x.Unicode(0x2014, 1)
		if !x.Stands(w) || x.Stands(w) {
			t.Errorf("%q stands for no character, or for two", w)
		}
	}
	for w := range breaks {
		x.Unicode(0x2014, 2)
		if x.Stands(w) || x.Stands("b") {
			t.Errorf("%q or the word after it stands for a character", w)
		}
	}
}

func TestCharsets(t *testing.T) {
	for v := range 256 {
		if c := FontCharset(v); c != "" && len(Decode([]byte{'a', 0xC4, 0xB1}, c)) == 0 {
			t.Errorf("charset %d, %s, decodes to nothing", v, c)
		}
	}
	for _, cp := range []int{437, 850, 852, 874, 932, 936, 949, 950, 1250, 1258, 10000, 54936, 65001} {
		if CodepageCharset(cp) == "" {
			t.Errorf("code page %d is not known", cp)
		}
	}
	if c := CodepageCharset(-1); c != "" {
		t.Errorf("code page -1 is %q", c)
	}
}

func FuzzLexer(f *testing.F) {
	f.Add([]byte(`{\rtf1\ansi{\fonttbl{\f0 Arial;}}\u-1?\'e9\bin4 }}}}\par x}`))
	f.Fuzz(func(t *testing.T, src []byte) {
		l := NewLexer(bytes.NewReader(src))
		for last := int64(0); ; {
			tok, ok, err := l.Next()
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				return
			}
			if tok.At < last || tok.At > int64(len(src)) || tok.At+tok.Len > int64(len(src)) {
				t.Fatalf("a token at %d, %d long, after one at %d in %d bytes", tok.At, tok.Len, last, len(src))
			}
			last = tok.At + tok.Len
		}
	})
}
