package email

import (
	"html"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	mail "github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/limits"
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
		{"no links", mail.Section{Text: "xhttp://a.example http://:x)( http https://[ http://b.example)))"}, `<p>xhttp://a.example http://:x)( http https://[ <a href="http://b.example">http://b.example</a>)))</p>`},
		{"flowed", mail.Section{Flowed: true, Text: "one \ntwo\n  three\n> q \n> r\n-- \nme"}, "<p>one two\n three</p><blockquote><p>q r</p></blockquote><p>-- \nme</p>"},
		{"flowed, spaces deleted", mail.Section{Flowed: true, DelSp: true, Text: "on \ne"}, "<p>one</p>"},
	} {
		var b page
		if err := writeText(&b, tc.s); err != nil {
			t.Fatal(err)
		}
		if got := b.String(); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
}

// TestWriteLinked_OnePass reads a line of a million addresses that do not read
// once, and one of as many brackets after an address.
func TestWriteLinked_OnePass(t *testing.T) {
	for _, line := range []string{strings.Repeat("http://:x", 1_000_000), "http://a.example/" + strings.Repeat(")", 1_000_000)} {
		var b page
		writeLinked(&b, line)
		if b.Len() < len(line) {
			t.Errorf("%d bytes of %d", b.Len(), len(line))
		}
	}
}

// TestWriteText_Quotes draws no more bars than leave room beside them, and
// prints the marks past those.
func TestWriteText_Quotes(t *testing.T) {
	var b page
	if err := writeText(&b, mail.Section{Text: strings.Repeat(">", 1000) + " x"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(b.String(), "<blockquote>"); got != maxQuoteDepth {
		t.Errorf("%d quotes", got)
	}
	if want := strings.Repeat("&gt;", 1000-maxQuoteDepth) + " x</p>"; !strings.Contains(b.String(), "<p>"+want) {
		t.Error("the marks past the bars do not print")
	}
}

// TestBodyHTML_KeepsTheLookOfEachPart gives each HTML document of a body of
// several the language, the direction and the style of its own body element.
func TestBodyHTML_KeepsTheLookOfEachPart(t *testing.T) {
	for name, tc := range map[string]struct{ html, want string }{
		"nothing":        {"<p>a</p>", "<div><p>a</p></div>"},
		"style":          {`<body class="k" style="color:red"><p>a</p>`, `<div class="k" style="color:red"><p>a</p></div>`},
		"right to left":  {`<html lang="ar" dir="rtl"><body>a`, `<div lang="ar" dir="rtl">a</div>`},
		"body over root": {`<html lang="ar"><body lang="he">a`, `<div lang="he">a</div>`},
		"colors":         {`<body bgcolor="#FFEEDD" text=navy style="margin:0">a`, `<div style="background-color:#FFEEDD;color:navy;margin:0">a</div>`},
		"no hash":        {`<body bgcolor="ffeedd">a`, `<div style="background-color:#ffeedd;">a</div>`},
		"not a color":    {`<body bgcolor="red;position:fixed" text="">a`, `<div>a</div>`},
		"style sheets":   {`<head><title>t</title><style>p{color:red}</style></head><body><p>a</p>b`, `<div><style>p{color:red}</style><p>a</p>b</div>`},
	} {
		src, _, err := bodyHTML(t.Context(), &mail.Message{Body: []mail.Section{{HTML: tc.html}, {Text: "end"}}})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		_, got, _ := strings.Cut(src, "<body>")
		if got, _, _ = strings.Cut(got, `<div class="litho-text">`); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

// TestBodyHTML_ChargesItsMarkup writes a text of many paragraphs whole, and
// fails one whose markup passes the memory limit.
func TestBodyHTML_ChargesItsMarkup(t *testing.T) {
	const n = 150_000
	m := &mail.Message{Body: []mail.Section{{Text: strings.Repeat("http://a.example\n\n", n)}}}
	src, _, err := bodyHTML(t.Context(), m)
	if err != nil || strings.Count(src, "<p><a ") != n {
		t.Errorf("%d links: %v", strings.Count(src, "<p><a "), err)
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	quotes := &mail.Message{Body: []mail.Section{{Text: strings.Repeat(strings.Repeat(">", maxQuoteDepth)+"x\n\n", 100_000)}}}
	if _, _, err := bodyHTML(ctx, quotes); limits.Field(err) != "MaxConvertMemoryBytes" || mem.Held() > 32<<20 {
		t.Errorf("quotes past the memory: %v", err)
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

// TestConvert_SymbolFonts reads the text of a body set in a symbol font as the
// symbols of that font, the character windows-1252 has at a code as that code,
// and keeps its spaces and every other text: no-break spaces indent the lists
// Outlook writes.
func TestConvert_SymbolFonts(t *testing.T) {
	fonts, err := text.NewFonts(t.Context(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	body := `<p><span style="font-family:Wingdings">&#xa7;<span style="font-family:serif">&#xa0;&#xa0;</span></span>&#xa7; one</p>` +
		`<p><span style="font-family:'Wingdings',serif">&#xfc;&#xa0;&#x178; J</span></p><p style="font-family:Symbol">a&#xb7;</p>`
	doc, err := Convert(t.Context(), &mail.Message{Subject: "s", Body: []mail.Section{{HTML: body}}}, nil, fonts, Options{Page: htmlconv.Options{MaxPages: 9}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var walk func(*typeset.StructElem)
	walk = func(e *typeset.StructElem) {
		if e.ActualText != "" {
			got = append(got, e.ActualText)
		}
		for _, k := range e.Kids {
			walk(k)
		}
	}
	walk(doc.Structure)
	if want := []string{"\u25aa", "\u2713", "\u2022", "\u263a", "\u03b1\u2022"}; !slices.Equal(got, want) {
		t.Errorf("symbols read as %q, want %q", got, want)
	}
}
