package email

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// uni, str8 and bin are the streams of a property of each type.
func uni(id uint32, s string) cfbtest.Entry {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return cfbtest.Entry{Name: valueName(id, typeUnicode), Data: b}
}

func str8(id uint32, s string) cfbtest.Entry {
	return cfbtest.Entry{Name: valueName(id, typeString8), Data: []byte(s)}
}

func bin(id uint32, b []byte) cfbtest.Entry {
	return cfbtest.Entry{Name: valueName(id, typeBinary), Data: b}
}

// fixed is a property stream with a header of n bytes and pairs of a tag and
// a value.
func fixed(n int, pairs ...uint64) cfbtest.Entry {
	b := make([]byte, n)
	for i := 0; i < len(pairs); i += 2 {
		b = binary.LittleEndian.AppendUint32(b, uint32(pairs[i]))
		b = binary.LittleEndian.AppendUint32(b, 6)
		b = binary.LittleEndian.AppendUint64(b, pairs[i+1])
	}
	return cfbtest.Entry{Name: propertyStream, Data: b}
}

func dir(name string, entries ...cfbtest.Entry) cfbtest.Entry {
	return cfbtest.Entry{Name: name, Entries: entries}
}

// testMSG is a message with recipients of each type, an inline picture, a
// file and an attached message.
func testMSG(t testing.TB, body ...cfbtest.Entry) []byte {
	t.Helper()
	const long = uint64(0x0003)
	recipient := func(n int, kind uint64, name, address string) cfbtest.Entry {
		return dir(fmt.Sprintf("%s#%08X", recipientPrefix, n), fixed(partHeader, propRecipientType<<16|long, kind), uni(propDisplayName, name), uni(propSMTPAddress, address))
	}
	return cfbtest.Build(t, 3, append([]cfbtest.Entry{
		fixed(fileHeader, propInternetCodepage<<16|long, 1251, propClientSubmitTime<<16|0x0040, 134_170_000_000_000_000),
		uni(propMessageClass, "IPM.Note"),
		uni(propSubject, "Отчёт"),
		uni(propRepresentingName, "Ada"),
		uni(propRepresentingType, "EX"),
		uni(propRepresentingEmail, "/O=ORG/CN=ADA"),
		uni(propRepresentingSMTP, "ada@example.com"),
		recipient(0, 1, "Ben", "ben@example.com"),
		recipient(1, 2, "'cc@example.com'", "cc@example.com"),
		recipient(2, 3, "Hidden", "hidden@example.com"),
		dir(attachmentPrefix+"#00000000", fixed(partHeader, 0x3705<<16|long, 1), bin(propAttachData, []byte("PNG")), uni(propAttachLongFilename, "in.png"), uni(propAttachContentID, "pic"), uni(propAttachMIMETag, "image/png")),
		dir(attachmentPrefix+"#00000001", fixed(partHeader, 0x3705<<16|long, 1), bin(propAttachData, []byte("data")), uni(propAttachLongFilename, "file.bin")),
		dir(attachmentPrefix+"#00000002", fixed(partHeader, 0x3705<<16|long, 5), dir(valueName(propAttachData, typeObject), fixed(innerHeader), uni(propSubject, "Inner"), uni(propBody, "Inner body"))),
	}, body...))
}

// rawRTF returns s as the value of propRTFCompressed that holds it as it is
// (MS-OXRTFCP, 2.1.3.1).
func rawRTF(s string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(s)+12))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
	return append(append(b, "MELA\x00\x00\x00\x00"...), s...)
}

func TestReadMSG(t *testing.T) {
	files := "file file.bin  4\nfile Inner.msg application/vnd.ms-outlook 54\n[Inner\ntext \"Inner body\"\n]\n"
	html := `<p>Hi <img src="cid:pic"></p>`
	rtf := `{\rtf1\ansi\ansicpg1251\fromhtml1 \deff0{\fonttbl{\f0\fcharset204 A;}}{\*\htmltag64 <p>}\htmlrtf {\htmlrtf0 \'cf\u1088?{\*\htmltag84 &nbsp;}{\*\mhtmltag x}{\*\htmltag <img src="cid:pic">}\htmlrtf }\htmlrtf0 {\*\htmltag72 </p>}}`
	for _, tc := range []struct {
		name  string
		body  []cfbtest.Entry
		want  string
		codes []warn.Code
	}{
		{"html", []cfbtest.Entry{bin(propHTML, []byte("\xcf "+html)), uni(propBody, "plain")}, fmt.Sprintf("html %q\n", "П "+html) + files, nil},
		{"html in rich text", []cfbtest.Entry{bin(propRTFCompressed, rawRTF(rtf)), uni(propBody, "plain")}, fmt.Sprintf("html %q\n", `<p>Пр&nbsp;<img src="cid:pic"></p>`) + files, nil},
		{"plain text", []cfbtest.Entry{str8(propBody, "\xcf\xf0")}, "text \"Пр\"\nfile in.png image/png 3\n" + files, nil},
		{"rich text and plain", []cfbtest.Entry{bin(propRTFCompressed, rawRTF(`{\rtf1\b x}`)), uni(propBody, "plain")}, "rtf \"{\\\\rtf1\\\\b x}\"\nfile in.png image/png 3\n" + files, nil},
		{"empty rich text", []cfbtest.Entry{bin(propRTFCompressed, rawRTF(`{\rtf1\par}`)), uni(propBody, "plain")}, "text \"plain\"\nfile in.png image/png 3\n" + files, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, warnings, err := readMSG(context.Background(), testMSG(t, tc.body...), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if got := show(m); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
			if got := codes(warnings); !slices.Equal(got, tc.codes) {
				t.Errorf("warnings %v, want %v", got, tc.codes)
			}
			if got, want := fmt.Sprint(m.Subject, m.From, m.To, m.Cc), "Отчёт[Ada <ada@example.com>] [Ben <ben@example.com>] [cc@example.com]"; got != want {
				t.Errorf("header %q, want %q", got, want)
			}
			if got := m.Date.Format("2006-01-02 15:04 -0700"); got != "2026-03-03 08:26 +0000" {
				t.Errorf("date %s", got)
			}
			data, err := dataOf(m.Attachments[len(m.Attachments)-2])
			if err != nil || string(data) != "data" {
				t.Errorf("file %q, %v", data, err)
			}
		})
	}
}

// TestReadMSG_TransportHeader takes the zone of the date, and the people the
// properties do not name, from the header the message had on the network.
func TestReadMSG_TransportHeader(t *testing.T) {
	m, _, err := readMSG(context.Background(), cfbtest.Build(t, 3, []cfbtest.Entry{
		fixed(fileHeader), uni(propTransportHeaders, "Received: x\r\n"+strings.ReplaceAll(testHead, "\n", "\r\n")), uni(propBody, "x"),
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(m.From, m.To, m.Date.Format(" 15:04 -0700")); got != "[Ada <ada@example.com>] [ben@example.com] 14:05 +0100" {
		t.Errorf("header %q", got)
	}
}

func TestReadMSG_Signed(t *testing.T) {
	m, _, err := readMSG(context.Background(), cfbtest.Build(t, 3, []cfbtest.Entry{
		fixed(fileHeader), uni(propMessageClass, "IPM.Note.SMIME.MultipartSigned"), uni(propBody, "stale"),
		dir(attachmentPrefix+"#00000000", fixed(partHeader), uni(propAttachLongFilename, "smime.p7m"),
			bin(propAttachData, crlf("Content-Type: multipart/signed; boundary=b\n\n--b\nContent-Type: text/plain\n\nSigned\n--b\nContent-Type: application/pkcs7-signature\n\ns\n--b--\n"))),
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := show(m); got != "text \"Signed\"\n" {
		t.Errorf("got %s", got)
	}
}

func TestReadMSG_Refusals(t *testing.T) {
	ctx := context.Background()
	for name, src := range map[string][]byte{
		"not a compound file":    []byte("From: a@example.com\r\n\r\nx"),
		"another compound file":  cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "WordDocument", Data: []byte("x")}}),
		"streams past the file ": overlapping(t),
	} {
		if _, _, err := readMSG(ctx, src, Options{}); !errors.Is(err, office.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := readMSG(ctx, testMSG(t, uni(propBody, strings.Repeat("x", 100))), Options{MaxTextBytes: 50}); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("text past the cap: %v", err)
	}
}

// overlapping is a message whose attachments all name the sectors of one.
func overlapping(t *testing.T) []byte {
	t.Helper()
	big := make([]byte, 20_000)
	entries := []cfbtest.Entry{fixed(fileHeader)}
	for i := range 20 {
		data := []byte("x")
		if i == 0 {
			data = big
		}
		entries = append(entries, dir(fmt.Sprintf("%s#%08X", attachmentPrefix, i), bin(propAttachData, data)))
	}
	doc := cfbtest.Build(t, 3, entries)
	le := binary.LittleEndian
	dirOff := (int(le.Uint32(doc[0x30:])) + 1) * 512
	var start, size uint32
	for off := dirOff; off < dirOff+128*(2*20+2); off += 128 {
		if doc[off+0x42] != 2 || le.Uint16(doc[off:]) != '_' || string([]byte{doc[off+4], doc[off+6]}) != "su" {
			continue
		}
		if start == 0 {
			start, size = le.Uint32(doc[off+0x74:]), le.Uint32(doc[off+0x78:])
			continue
		}
		le.PutUint32(doc[off+0x74:], start)
		le.PutUint32(doc[off+0x78:], size)
	}
	return doc
}

func TestDecompressRTF(t *testing.T) {
	// MS-OXRTFCP, 4.1.1 and 4.2.1: the two examples of the specification.
	simple := []byte{
		0x2d, 0x00, 0x00, 0x00, 0x2b, 0x00, 0x00, 0x00, 0x4c, 0x5a, 0x46, 0x75, 0xf1, 0xc5, 0xc7, 0xa7,
		0x03, 0x00, 0x0a, 0x00, 0x72, 0x63, 0x70, 0x67, 0x31, 0x32, 0x35, 0x42, 0x32, 0x0a, 0xf3, 0x20, 0x68, 0x65, 0x6c,
		0x09, 0x00, 0x20, 0x62, 0x77, 0x05, 0xb0, 0x6c, 0x64, 0x7d, 0x0a, 0x80, 0x0f, 0xa0,
	}
	crossing := []byte{
		0x1a, 0x00, 0x00, 0x00, 0x1c, 0x00, 0x00, 0x00, 0x4c, 0x5a, 0x46, 0x75, 0xe2, 0xd4, 0x4b, 0x51,
		0x41, 0x00, 0x04, 0x20, 0x57, 0x58, 0x59, 0x5a, 0x0d, 0x6e, 0x7d, 0x01, 0x0e, 0xb0,
	}
	for _, tc := range []struct {
		name string
		in   []byte
		want string
		ok   bool
	}{
		{"simple", simple, "{\\rtf1\\ansi\\ansicpg1252\\pard hello world}\r\n", true},
		{"crossing", crossing, "{\\rtf1 WXYZWXYZWXYZWXYZWXYZ}", true},
		{"cut", simple[:30], "{\\rtf1\\ansi\\ansicpg125", false},
		{"short", simple[:10], "", false},
		{"other kind", append([]byte("12345678XXXX1234"), 1), "", false},
	} {
		got, ok := decompressRTF(tc.in, 1<<20)
		if !strings.HasPrefix(string(got), tc.want) || tc.ok && string(got) != tc.want || ok != tc.ok {
			t.Errorf("%s: %q, %v", tc.name, got, ok)
		}
	}
	if got, _ := decompressRTF(simple, 10); len(got) > 10+17 {
		t.Errorf("%d bytes past the limit of 10", len(got))
	}
}

func TestReadRTF(t *testing.T) {
	r := newReading(context.Background(), Options{})
	for _, tc := range []struct {
		name, in, want string
		source         rtfSource
	}{
		{"surrogates and fallbacks", `{\rtf1\uc2\u-10179 ab\u-8704 cd!\uc0\u233 x}`, "😀!éx", rtfOwn},
		{"binary", "{\\rtf1 a\\bin3 }}}b}", "ab", rtfOwn},
		{"binary past the end", `{\rtf1 a\bin99999 b}`, "a", rtfOwn},
		{"hidden groups", `{\rtf1\fromhtml1 {\htmlrtf {\b x}\htmlrtf0 y}z}`, "yz", rtfFromHTML},
		{"characters", `{\rtf1\fromhtml1 a\~b\par c}`, "a&nbsp;b\r\nc", rtfFromHTML},
		{"line end after a character without a stand-in", `{\rtf1\fromhtml1 a\u8212\par b}`, "a—\r\nb", rtfFromHTML},
		{"from text", `{\rtf1\ansi\fromtext a\line b}`, "a\r\nb", rtfFromText},
		{"double bytes", `{\rtf1\ansicpg932 \'82\'a0}`, "あ", rtfOwn},
		{"unbalanced", `{\rtf1 a}}}}b\`, "ab", rtfOwn},
		{"deep", `{\rtf1 ` + strings.Repeat("{", limits.DefaultMaxConvertDepth-1) + "a" + strings.Repeat("}", limits.DefaultMaxConvertDepth-1) + "b}", "ab", rtfOwn},
		{"not rich text", "hello", "", 0},
	} {
		got, err := r.readRTF([]byte(tc.in))
		if err != nil || got.text != tc.want || got.source != tc.source {
			t.Errorf("%s: %q %d, %v; want %q", tc.name, got.text, got.source, err, tc.want)
		}
	}
	_, err := r.readRTF([]byte(`{\rtf1 ` + strings.Repeat("{", limits.DefaultMaxConvertDepth)))
	if limits.Field(err) != "MaxConvertDepth" {
		t.Errorf("groups past the depth: %v", err)
	}
}
