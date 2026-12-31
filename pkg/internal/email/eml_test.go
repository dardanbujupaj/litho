package email

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

const testHead = "From: Ada <ada@example.com>\nTo: ben@example.com\nSubject: S\nDate: Tue, 3 Mar 2026 14:05:00 +0100\n"

// crlf returns s with the line ends of the network.
func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

func readTest(t *testing.T, src string) (*Message, []typeset.Warning) {
	t.Helper()
	m, warnings, err := readEML(context.Background(), crlf(src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return m, warnings
}

func codes(warnings []typeset.Warning) []warn.Code {
	var out []warn.Code
	for _, w := range warnings {
		if !slices.Contains(out, w.Code) {
			out = append(out, w.Code)
		}
	}
	return out
}

// show writes what a message shows, a line a piece.
func show(m *Message) string {
	var b strings.Builder
	for _, s := range m.Body {
		switch {
		case s.HTML != "":
			fmt.Fprintf(&b, "html %q\n", strings.TrimSpace(s.HTML))
		case s.RTF != nil:
			fmt.Fprintf(&b, "rtf %q\n", s.RTF)
		case s.Picture != "":
			fmt.Fprintf(&b, "picture %s\n", s.Name)
		default:
			fmt.Fprintf(&b, "text %q\n", strings.TrimSpace(s.Text))
		}
	}
	for _, a := range m.Attachments {
		fmt.Fprintf(&b, "file %s %s %d\n", a.Name, a.MIMEType, a.Size)
		if a.Message != nil {
			b.WriteString("[" + a.Message.Subject + "\n" + show(a.Message) + "]\n")
		}
	}
	return b.String()
}

func TestReadEML_Structure(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("PNG"))
	for _, tc := range []struct {
		name, src, want string
		codes           []warn.Code
	}{
		{"plain", "\nHello\nyou\n", "text \"Hello\\r\\nyou\"\n", nil},
		{"alternative takes HTML", `MIME-Version: 1.0
Content-Type: multipart/alternative; boundary=b

preamble
--b
Content-Type: text/plain

Plain
--b
Content-Type: text/html

<p>Rich</p>
--b--
epilogue`, "html \"<p>Rich</p>\"\n", nil},
		{"alternative with an empty HTML", `Content-Type: multipart/alternative; boundary=b

--b
Content-Type: text/plain

Plain
--b
Content-Type: text/html

<html><body><p>&nbsp;</p></body></html>
--b--`, "text \"Plain\"\n", nil},
		{"related picture named by the body", `Content-Type: multipart/related; boundary=b

--b
Content-Type: text/html

<img src="cid:a%40b"><img src="cid:zz">
--b
Content-Type: image/png; name=logo.png
Content-ID: <a@b>
Content-Transfer-Encoding: base64

` + png + `
--b
Content-Type: image/png; name=other.png
Content-ID: <c@d>
Content-Transfer-Encoding: base64

` + png + `
--b--`, "html \"<img src=\\\"cid:a%40b\\\"><img src=\\\"cid:zz\\\">\"\nfile other.png image/png 3\n", nil},
		{"mixed with files", `Content-Type: multipart/mixed; boundary="b b"

--b b
Content-Type: text/plain

One
--b b
Content-Type: image/png; name=in.png
Content-Disposition: inline
Content-Transfer-Encoding: base64

` + png + `
--b b
Content-Type: application/pdf
Content-Disposition: attachment; filename*0*=utf-8''r%C3%A9; filename*1=port.pdf
Content-Transfer-Encoding: base64

` + png + `
--b b
Content-Type: application/pdf; name="../../etc/passwd"
Content-Disposition: attachment

x
--b b
Content-Type: text/plain

Two
--b b--`, "text \"One\"\npicture in.png\ntext \"Two\"\nfile in.png image/png 3\nfile réport.pdf application/pdf 3\nfile passwd application/pdf 1\n", nil},
		{"forwarded", `Content-Type: multipart/mixed; boundary=b

--b
Content-Type: text/plain

See
--b
Content-Type: message/rfc822

Subject: Inner a/b
From: c@example.com

Body
--b--`, "text \"See\"\nfile Inner a-b.eml message/rfc822 47\n[Inner a/b\ntext \"Body\"\n]\n", nil},
		{"no closing delimiter", "Content-Type: multipart/mixed; boundary=b\n\n--b\n\nOne\n--b\n\nTwo\n", "text \"One\"\ntext \"Two\"\n", nil},
		{"wrong boundary", "Content-Type: multipart/mixed; boundary=other\n\n--bound\nContent-Type: text/plain\n\nOne\n--bound--\n", "text \"One\"\n", []warn.Code{warn.PartMalformed}},
		{"no boundary at all", "Content-Type: multipart/mixed\n\nJust text\n", "text \"Just text\"\n", []warn.Code{warn.PartMalformed}},
		{"unknown encoding", "Content-Transfer-Encoding: x-odd\n\nText\n", "text \"Text\"\n", []warn.Code{warn.PartMalformed}},
		{"quoted-printable", "Content-Type: text/plain; charset=iso-8859-1\nContent-Transfer-Encoding: quoted-printable\n\ncaf=E9 =\nau lait =ZZ\n", "text \"café au lait =ZZ\"\n", nil},
		{"wrong charset", "Content-Type: text/plain; charset=utf-8\n\ncaf\xe9\n", "text \"café\"\n", []warn.Code{warn.EncodingGuessed}},
		{"damaged utf-8", "Content-Type: text/plain; charset=utf-8\n\nété été été été été caf\xe9\n", "text \"été été été été été caf\ufffd\"\n", []warn.Code{warn.EncodingGuessed}},
		{"unknown charset", "Content-Type: text/plain; charset=x-none\n\ncafé\n", "text \"café\"\n", []warn.Code{warn.EncodingGuessed}},
		{"signed", `Content-Type: multipart/signed; boundary=b; protocol="application/pgp-signature"

--b
Content-Type: text/plain

Signed
--b
Content-Type: application/pgp-signature

sig
--b--`, "text \"Signed\"\n", nil},
		{"winmail.dat", "Content-Type: application/ms-tnef; name=winmail.dat\n\nx\n", "file winmail.dat application/ms-tnef 3\n", []warn.Code{warn.ContentUnsupported}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, warnings := readTest(t, testHead+tc.src)
			if got := show(m); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
			if got := codes(warnings); !slices.Equal(got, tc.codes) {
				t.Errorf("warnings %v, want %v", got, tc.codes)
			}
		})
	}
}

func TestReadEML_Header(t *testing.T) {
	m, _ := readTest(t, `From: "Marsh, Ada" <ada@example.com>
To: =?utf-8?Q?J=C3=B6rg?= <j@example.com>, Team: x@example.com, y@example.com;,
	bare@example.com (Bare Name)
Cc: =?iso-8859-1?B?6Q==?= <e@example.com>
Bcc: hidden@example.com
Subject: =?utf-8?B?w6k=?= =?utf-8?Q?t=C3=A9?=
 folded `+"\u202e"+`txt.exe
Date: Tue, 3 Mar 2026 14:05:00 +0100 (CET)

x`)
	for _, tc := range []struct{ name, got, want string }{
		{"from", fmt.Sprint(m.From), "[Marsh, Ada <ada@example.com>]"},
		{"to", fmt.Sprint(m.To), "[Jörg <j@example.com> x@example.com y@example.com Bare Name <bare@example.com>]"},
		{"cc", fmt.Sprint(m.Cc), "[é <e@example.com>]"},
		{"subject", m.Subject, "été folded txt.exe"},
		{"date", m.Date.Format("2006-01-02 15:04 -0700"), "2026-03-03 14:05 +0100"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestReadEML_Dates(t *testing.T) {
	for in, want := range map[string]string{
		"Tue, 3 Mar 2026 14:05:00 +0100":  "2026-03-03 14:05 +0100",
		"3 Mar 26 14:05 EST":              "2026-03-03 14:05 -0500",
		"Tue Mar  3 14:05:00 2026":        "2026-03-03 14:05 +0000",
		"Tue, 03 Mar 2026 14:05:00 GMT":   "2026-03-03 14:05 +0000",
		"Tue, 3 Mar 2026 14:05:00 -0000":  "2026-03-03 14:05 +0000",
		"yesterday":                       "",
		"Tue, 33 Mar 2026 14:05:00 +0100": "",
	} {
		m, _ := readTest(t, "From: a@example.com\nDate: "+in+"\n\nx")
		got := ""
		if !m.Date.IsZero() {
			got = m.Date.Format("2006-01-02 15:04 -0700")
		} else if m.RawDate != in {
			t.Errorf("%q: raw date %q", in, m.RawDate)
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestReadEML_NotAMessage(t *testing.T) {
	for _, src := range []string{"", "Hello: this is a letter\n\nx", "%PDF-1.7\n", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"} {
		if _, _, err := readEML(context.Background(), []byte(src), Options{}); !errors.Is(err, office.ErrMalformed) {
			t.Errorf("%q: %v", src, err)
		}
	}
}

// TestReadEML_Caps passes each cap of the reader.
func TestReadEML_Caps(t *testing.T) {
	t.Run("depth", func(t *testing.T) {
		nested := func(levels int, kind string) string {
			var b strings.Builder
			b.WriteString(testHead)
			for i := range levels {
				fmt.Fprintf(&b, "Content-Type: multipart/%s; boundary=b%d.\n\n--b%d.\n", kind, i, i)
			}
			b.WriteString("\ndeep\n")
			return b.String()
		}
		for _, kind := range []string{"mixed", "alternative"} {
			m, warnings := readTest(t, nested(limits.DefaultMaxConvertDepth, kind))
			if len(warnings) != 0 || len(m.Body) != 1 || strings.TrimSpace(m.Body[0].Text) != "deep" {
				t.Errorf("multipart/%s: warnings %v, body %+v", kind, warnings, m.Body)
			}
			_, _, err := readEML(context.Background(), crlf(nested(limits.DefaultMaxConvertDepth+1, kind)), Options{})
			if limits.Field(err) != "MaxConvertDepth" {
				t.Errorf("multipart/%s past the depth: %v", kind, err)
			}
		}
	})
	t.Run("parts", func(t *testing.T) {
		const n = 20_000
		m, warnings := readTest(t, testHead+"Content-Type: multipart/mixed; boundary=b\n\n"+strings.Repeat("--b\nContent-Type: application/x\n\nx\n", n))
		if len(warnings) > 0 || len(m.Attachments) != n {
			t.Errorf("warnings %v, %d attachments", codes(warnings), len(m.Attachments))
		}
	})
	t.Run("addresses", func(t *testing.T) {
		m, _ := readTest(t, "From: a@example.com\nTo: "+strings.Repeat("a@example.com, ", 20_000)+"\n\nx")
		if len(m.To) != 20_000 {
			t.Errorf("%d addresses", len(m.To))
		}
	})
	t.Run("header", func(t *testing.T) {
		long := strings.Repeat("word ", 500_000) + "end"
		word := "=?utf-8?q?" + strings.Repeat("a", 50_000) + "?="
		date := strings.Repeat("soon ", 200) + "end"
		m, warnings := readTest(t, "From: a@example.com\nSubject: "+long+"\nDate: "+date+"\nTo: "+word+" <b@example.com>\n\nx")
		if len(warnings) > 0 || m.Subject != long || m.RawDate != date || len(m.To) != 1 || m.To[0].Name != strings.Repeat("a", 50_000) || len(m.Body) != 1 {
			t.Errorf("warnings %v, a subject of %d bytes, a date of %d, %d recipients", codes(warnings), len(m.Subject), len(m.RawDate), len(m.To))
		}
	})
	t.Run("memory", func(t *testing.T) {
		for name, src := range map[string]string{
			"parts":     testHead + "Content-Type: multipart/mixed; boundary=b\n\n" + strings.Repeat("--b\n\nx\n", 10_000),
			"addresses": "From: a@example.com\nTo: " + strings.Repeat("a, ", 100_000) + "\n\nx",
			"fields":    "From: a@example.com\n" + strings.Repeat("a: b\n", 100_000) + "\nx",
			"subject":   "From: a@example.com\nSubject: " + strings.Repeat("x", 3<<20) + "\n\nx",
		} {
			ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
			if _, _, err := readEML(ctx, crlf(src), Options{}); limits.Field(err) != "MaxConvertMemoryBytes" {
				t.Errorf("%s: %v", name, err)
			}
			done()
		}
	})
	t.Run("text", func(t *testing.T) {
		_, _, err := readEML(context.Background(), crlf(testHead+"\n"+strings.Repeat("x", 100)), Options{MaxTextBytes: 50})
		if !errors.Is(err, limits.ErrInputTooLarge) {
			t.Errorf("error %v", err)
		}
	})
	t.Run("name", func(t *testing.T) {
		m, _ := readTest(t, testHead+"Content-Type: application/pdf; name=\""+strings.Repeat("é", 2*maxNameRunes)+".pdf\"\n\nx")
		if name := []rune(m.Attachments[0].Name); len(name) != maxNameRunes || !strings.HasSuffix(string(name), ".pdf") {
			t.Errorf("a name of %d characters", len(name))
		}
	})
}

func TestReadEML_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := readEML(ctx, crlf(testHead+"\nx"), Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
}

func TestMessage_Files(t *testing.T) {
	m, _ := readTest(t, testHead+`Content-Type: multipart/related; boundary=b

--b
Content-Type: text/html
Content-Location: http://site.example/dir/page.html

<img src="cid:i"><img src="pic.png">
--b
Content-Type: image/png
Content-ID: <i>
Content-Transfer-Encoding: base64

UE5H
--b
Content-Type: image/png
Content-Location: http://site.example/dir/pic.png

two
--b--`)
	if len(m.Attachments) != 0 {
		t.Fatalf("attachments %s", show(m))
	}
	f := m.Files(context.Background())
	for u, want := range map[string]string{"cid:i": "PNG", "http://site.example/dir/pic.png": "two"} {
		b, err := fs.ReadFile(f, f.Path(u))
		if err != nil || string(b) != want {
			t.Errorf("%s: %q, %v", u, b, err)
		}
	}
	for _, name := range []string{"part/2", "part/-1", "../x", "part/99999999999999999999"} {
		if _, err := f.Open(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.Path("cid:none") != "" {
		t.Error("a missing part has a path")
	}
}

func TestUniqueName(t *testing.T) {
	seen := map[string]int{}
	var got []string
	for _, n := range []string{"a.txt", "a.txt", "a (2).txt", "a.txt", "b"} {
		got = append(got, UniqueName(seen, n))
	}
	if want := []string{"a.txt", "a (2).txt", "a (2) (2).txt", "a (3).txt", "b"}; !slices.Equal(got, want) {
		t.Errorf("names %q, want %q", got, want)
	}
}
