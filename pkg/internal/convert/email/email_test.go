package email

import (
	"html"
	"path/filepath"
	"strings"
	"testing"
	"time"

	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	mail "github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestTranslations_Complete(t *testing.T) {
	all := map[string]labels{"en": english}
	for lang, l := range translations {
		all[lang] = l
	}
	for lang, l := range all {
		for i, s := range []string{l.from, l.to, l.cc, l.date, l.attachments, l.noSubject} {
			if strings.TrimSpace(s) == "" {
				t.Errorf("%s: label %d is empty", lang, i)
			}
		}
	}
	for loc, want := range map[models.Locale]string{"": "en", "fr-CA": "fr", "zh-TW": "zh-Hant", "zh-CN": "zh-Hans", "is-IS": "en", "no-NO": "nb"} {
		if _, got := words(loc); got != want {
			t.Errorf("%q: labels in %q, want %q", loc, got, want)
		}
	}
}

func TestWriteText(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    mail.Section
		want string
	}{
		{"paragraphs", mail.Section{Text: "\na\r\nb\n\n  c  d\n\n"}, "<p>a\nb</p><p>  c  d</p>"},
		{"markup is text", mail.Section{Text: "<b>&"}, "<p>&lt;b&gt;&amp;</p>"},
		{"quotes", mail.Section{Text: "x\n> a\n>> b\n> > c\n>d\ny"}, "<p>x</p><blockquote><p>a</p><blockquote><p>b\nc</p></blockquote><p>d</p></blockquote><p>y</p>"},
		{"links", mail.Section{Text: `see (http://a.example/x_(y)), https://b.example/?a=1&b="2" xhttp://c.example http:// end`}, `<p>see (<a href="http://a.example/x_(y)">http://a.example/x_(y)</a>), <a href="https://b.example/?a=1&amp;b=">https://b.example/?a=1&amp;b=</a>&#34;2&#34; xhttp://c.example http:// end</p>`},
		{"flowed", mail.Section{Flowed: true, Text: "one \ntwo\n  three\n> q \n> r\n-- \nme"}, "<p>one two\n three</p><blockquote><p>q r</p></blockquote><p>-- \nme</p>"},
		{"flowed, spaces deleted", mail.Section{Flowed: true, DelSp: true, Text: "on \ne"}, "<p>one</p>"},
	} {
		var b strings.Builder
		n := 0
		writeText(&b, tc.s, &n)
		if got := b.String(); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
}

// TestWriteText_Caps passes the caps on the elements and the quotes.
func TestWriteText_Caps(t *testing.T) {
	var b strings.Builder
	n := 0
	writeText(&b, mail.Section{Text: strings.Repeat("http://a.example\n\n", maxTextElements)}, &n)
	if n > maxTextElements+1 || strings.Count(b.String(), "http://a.example") < maxTextElements {
		t.Errorf("%d elements", n)
	}
	b.Reset()
	n = 0
	writeText(&b, mail.Section{Text: strings.Repeat(">", 1000) + " x"}, &n)
	if got := strings.Count(b.String(), "<blockquote>"); got != maxQuoteDepth {
		t.Errorf("%d quotes", got)
	}
}

func TestDate(t *testing.T) {
	zone := time.FixedZone("", -5*3600)
	at := time.Date(2026, 3, 3, 9, 5, 0, 0, zone)
	for _, tc := range []struct {
		m    mail.Message
		loc  models.Locale
		want string
	}{
		{mail.Message{Date: at}, "en-US", "Tuesday, March 3, 2026, 9:05 AM UTC-05:00"},
		{mail.Message{Date: at}, "de-DE", "Dienstag, 3. März 2026, 09:05 UTC-05:00"},
		{mail.Message{Date: at.UTC(), NoZone: true}, "en-US", "Tuesday, March 3, 2026, 2:05 PM"},
		{mail.Message{RawDate: "some day"}, "en-US", "some day"},
		{mail.Message{Date: time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC)}, "en-US", "1601-01-01 00:00 +00:00"},
		{mail.Message{}, "en-US", ""},
	} {
		if got := date(&tc.m, tc.loc); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.loc, got, tc.want)
		}
	}
}

func TestBlock_EscapesTheMessage(t *testing.T) {
	const evil = `"><script>x</script><img src=x>`
	got := block(&mail.Message{
		Subject: evil, Lang: evil, RawDate: evil, From: []mail.Address{{Name: evil, Email: evil}},
		Attachments: []mail.Attachment{{Name: evil}},
	}, "en-US")
	if strings.Contains(got, "<script") || strings.Contains(got, "<img") {
		t.Errorf("markup of the message in the block: %s", got)
	}
}

// TestAddresses_Commas checks that one person never reads as two.
func TestAddresses_Commas(t *testing.T) {
	got := addresses([]mail.Address{
		{Name: "Bob", Email: "bob@example.org"},
		{Name: "Smith, Carol", Email: "carol@example.org"},
		{Name: "Jones, Dan"},
		{Name: `X", "Y`, Email: "x@example.org"},
	})
	want := `Bob <bob@example.org>, "Smith, Carol" <carol@example.org>, "Jones, Dan", "X\", \"Y" <x@example.org>`
	if got = html.UnescapeString(strings.NewReplacer("<bdi>", "", "</bdi>", "").Replace(got)); got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// TestBlock_NoBorder keeps the rule a box: Poppler draws hairlines on the
// other edges of a border of one side.
func TestBlock_NoBorder(t *testing.T) {
	fonts, err := text.NewFonts(t.Context(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Convert(t.Context(), &mail.Message{Subject: "s"}, nil, fonts, Options{Page: htmlconv.Options{MaxPages: 9}})
	if err != nil {
		t.Fatal(err)
	}
	var rings func([]typeset.Fragment) int
	rings = func(list []typeset.Fragment) (n int) {
		for _, f := range list {
			switch f := f.(type) {
			case *typeset.Group:
				n += rings(f.Content)
			case *typeset.Path:
				if f.Fill != nil && f.Fill.Rule == typeset.EvenOdd {
					n++
				}
			}
		}
		return n
	}
	if n := rings(doc.Pages[0].Content); n != 0 {
		t.Errorf("%d paths with a hole in the block", n)
	}
}
