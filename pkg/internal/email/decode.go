package email

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"

	"github.com/gotenberg/litho/pkg/internal/convert/textfile"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// transfer names how a part's bytes are encoded (RFC 2045, 6).
type transfer int

const (
	identity transfer = iota
	quotedPrintable
	base64Encoded
)

// transferOf reads a Content-Transfer-Encoding value. Bytes of an encoding
// it does not know come as they are.
func (r *reading) transferOf(v string) transfer {
	v = strings.ToLower(strings.Trim(clean(v), `"; `))
	switch v {
	case "", "7bit", "8bit", "binary", "7-bit", "8-bit":
		return identity
	case "quoted-printable":
		return quotedPrintable
	case "base64":
		return base64Encoded
	}
	r.warn(warn.PartMalformed, warn.Approximated, "a part of the unknown transfer encoding %q is read as it is", warn.Shown(v))
	return identity
}

// reader returns a reader of s decoded.
func (t transfer) reader(ctx context.Context, s span) io.Reader {
	switch t {
	case quotedPrintable:
		return &decoder{src: s.reader(ctx), step: stepQuotedPrintable}
	case base64Encoded:
		d := &base64Digits{}
		return &decoder{src: s.reader(ctx), step: d.step}
	case identity:
	}
	return s.reader(ctx)
}

// most returns the most bytes n bytes decode to.
func (t transfer) most(n int64) int64 {
	if t == base64Encoded {
		return n/4*3 + 3
	}
	return n
}

// size returns the length of s decoded, without holding it.
func (r *reading) size(s span, enc transfer) int64 {
	if enc == identity {
		return s.n
	}
	n, err := io.Copy(io.Discard, enc.reader(r.ctx, s))
	if err != nil && r.failed == nil {
		r.failed = fmt.Errorf("reading the message: %w", err)
	}
	return n
}

// decodeBytes is how many encoded bytes a decoder reads at once.
const decodeBytes = 16 << 10

// decoder decodes src piece by piece.
type decoder struct {
	src io.Reader
	// step appends the decoded bytes of in to out, and returns how many bytes of in
	// it took: fewer than all where the next ones decide what the last mean,
	// which it is given again with those. end says that none follows.
	step func(out, in []byte, end bool) (decoded []byte, taken int)
	// in holds the bytes read and not taken, out those decoded and not
	// returned.
	in, out []byte
	buf     []byte
	err     error
}

func (d *decoder) Read(p []byte) (int, error) {
	for len(d.out) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		if d.in == nil {
			d.in = make([]byte, 0, decodeBytes)
		}
		if len(d.in) == cap(d.in) {
			d.in = slices.Grow(d.in, cap(d.in))
		}
		n, err := d.src.Read(d.in[len(d.in):cap(d.in)])
		d.in = d.in[:len(d.in)+n]
		d.err = err
		if err != nil && err != io.EOF {
			return 0, err
		}
		if n == 0 && err == nil {
			continue
		}
		var taken int
		d.buf, taken = d.step(d.buf[:0], d.in, err == io.EOF)
		d.out = d.buf
		d.in = d.in[:copy(d.in, d.in[taken:])]
	}
	n := copy(p, d.out)
	d.out = d.out[n:]
	return n, nil
}

// noDigit is the value of a byte outside the base64 alphabet: it has a bit no
// digit has.
const noDigit = 0x80

// base64Values gives the value of each digit of the base64 alphabet (RFC 2045,
// 6.8), noDigit for another byte.
var base64Values = func() (t [256]byte) {
	for i := range t {
		t[i] = noDigit
	}
	for i, c := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/" {
		t[c] = byte(i)
	}
	return t
}()

// base64Digits are the digits met that no byte is made of yet, the low bits of
// acc.
type base64Digits struct {
	acc  uint32
	bits int
}

// step appends in decoded to out. Bytes outside the alphabet are skipped, as
// RFC 2045, 6.8 asks, and padding ends a run of digits, after which another may
// start: some applications join texts encoded apart.
func (d *base64Digits) step(out, in []byte, _ bool) ([]byte, int) {
	out = slices.Grow(out, len(in)/4*3+3)
	for i := 0; i < len(in); {
		if d.bits == 0 && i+4 <= len(in) {
			a, b, c, e := base64Values[in[i]], base64Values[in[i+1]], base64Values[in[i+2]], base64Values[in[i+3]]
			if (a|b|c|e)&noDigit == 0 {
				out = append(out, a<<2|b>>4, b<<4|c>>2, c<<6|e)
				i += 4
				continue
			}
		}
		v := base64Values[in[i]]
		if v == noDigit {
			if in[i] == '=' {
				d.acc, d.bits = 0, 0
			}
			i++
			continue
		}
		i++
		d.acc = d.acc<<6 | uint32(v)
		if d.bits += 6; d.bits >= 8 {
			d.bits -= 8
			out = append(out, byte(d.acc>>d.bits&0xFF))
		}
	}
	return out, len(in)
}

// decodeBase64 returns raw decoded.
func decodeBase64(raw []byte) []byte {
	out, _ := (&base64Digits{}).step(nil, raw, true)
	return out
}

// hexDigit returns the value of a hexadecimal digit, -1 for another byte.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// hexByte returns the byte of the two digits hi and lo, each from 0 to 15.
func hexByte(hi, lo int) byte { return byte((hi<<4 | lo) & 0xFF) }

// maxSoftBreak caps the spaces before the line end of a soft line break. The
// lines of the encoding have 76 bytes (RFC 2045, 6.7).
const maxSoftBreak = 4 << 10

// stepQuotedPrintable appends in decoded to out (RFC 2045, 6.7). An "=" that
// starts no code is itself.
func stepQuotedPrintable(out, in []byte, end bool) ([]byte, int) {
	for at := 0; at < len(in); {
		i := bytes.IndexByte(in[at:], '=')
		if i < 0 {
			return append(out, in[at:]...), len(in)
		}
		out = append(out, in[at:at+i]...)
		at += i
		rest := in[at:]
		if !end && len(rest) < maxSoftBreak+3 && len(bytes.TrimLeft(rest[1:], " \t\r")) < 2 {
			// The code or the line break may go on in what follows.
			return out, at
		}
		if len(rest) >= 3 {
			if hi, lo := hexDigit(rest[1]), hexDigit(rest[2]); hi >= 0 && lo >= 0 {
				out = append(out, hexByte(hi, lo))
				at += 3
				continue
			}
		}
		// A soft line break, spaces before its line end included.
		n := 1
		for n < len(rest) && n <= maxSoftBreak && (rest[n] == ' ' || rest[n] == '\t') {
			n++
		}
		switch {
		case n == len(rest):
			return out, len(in)
		case rest[n] == '\r' || rest[n] == '\n':
			l, _ := line(rest)
			n = len(l) + 1
			if rest[len(l)] == '\r' && n < len(rest) && rest[n] == '\n' {
				n++
			}
			at += n
		default:
			out = append(out, '=')
			at++
		}
	}
	return out, len(in)
}

// decodeQuotedPrintable returns raw decoded.
func decodeQuotedPrintable(raw []byte) []byte {
	out, _ := stepQuotedPrintable(make([]byte, 0, len(raw)), raw, true)
	return out
}

// charsetEncoding returns the encoding a charset names, nil for one that is
// not known. The names are the WHATWG's, which read "iso-8859-1" as
// Windows-1252 as mail applications do, then IANA's.
func charsetEncoding(name string) encoding.Encoding {
	name = strings.ToLower(strings.Trim(strings.TrimSpace(name), `"'`))
	switch name {
	case "cp932", "windows-31j":
		name = "shift_jis"
	case "cp936":
		name = "gbk"
	case "cp949":
		name = "euc-kr"
	case "cp950":
		name = "big5"
	}
	if e, err := htmlindex.Get(name); err == nil {
		return e
	}
	if e, err := ianaindex.MIME.Encoding(name); err == nil && e != nil {
		return e
	}
	if n, ok := strings.CutPrefix(name, "cp"); ok {
		if e, err := htmlindex.Get("windows-" + n); err == nil {
			return e
		}
	}
	return nil
}

// decodeCharset returns data, text of the encoding charset names, as UTF-8.
//
// Where charset is empty, names US-ASCII for bytes that are not, names
// UTF-8 for bytes that are not, or is not known, the text is read in UTF-8
// when it is valid and else in the locale's encoding, with a warning.
func (r *reading) decodeCharset(data []byte, charset string) string {
	ascii := true
	for _, c := range data {
		if c >= utf8.RuneSelf || c == 0x1B || c == 0 {
			ascii = false
			break
		}
	}
	name := strings.ToLower(strings.TrimSpace(charset))
	if ascii && !strings.HasPrefix(name, "utf-16") && !strings.HasPrefix(name, "utf-7") && !strings.HasPrefix(name, "unicode-") {
		return string(data)
	}
	if name != "" && name != "us-ascii" && name != "ascii" {
		e := charsetEncoding(name)
		switch e {
		case nil:
			r.warn(warn.EncodingGuessed, warn.Approximated, "the text encoding %q is not known: another is guessed", warn.Shown(charset))
		case unicode.UTF8:
			if data = bytes.TrimPrefix(data, []byte("\uFEFF")); utf8.Valid(data) {
				return string(data)
			}
			if mostlyUTF8(data) {
				return strings.ToValidUTF8(string(data), "\uFFFD")
			}
		default:
			if out, err := e.NewDecoder().Bytes(data); err == nil {
				return string(out)
			}
		}
	}
	text, warnings, err := textfile.Decode(r.ctx, data, r.Locale)
	if err != nil {
		// The context ended or the budget refused the text: the walk stops at
		// its next checkpoint.
		return strings.ToValidUTF8(string(data), "\uFFFD")
	}
	for _, w := range warnings {
		r.warn(w.Code, w.Effect, "%s", w.Message)
	}
	return text
}

// mostlyUTF8 reports text that is UTF-8 but for a few bytes, such as one a
// server cut: over nine in ten of its characters outside ASCII are valid.
func mostlyUTF8(data []byte) bool {
	valid, invalid := 0, 0
	for len(data) > 0 {
		c, n := utf8.DecodeRune(data)
		switch {
		case c == utf8.RuneError && n == 1:
			invalid++
		case n > 1:
			valid++
		}
		data = data[n:]
	}
	return valid > 9*invalid
}
