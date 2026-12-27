package pdf

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// forwardOf is a part that forwards an email of parts.
func forwardOf(subject string, parts ...string) string {
	src := strings.ReplaceAll(emailOf(parts...), "\r\n", "\n")
	src = strings.ReplaceAll(src, "The real subject", subject)
	return "Content-Type: message/rfc822\n\n" + strings.ReplaceAll(src, "bound", "bound-of-"+strings.ToLower(subject))
}

// attachedText is a part that attaches a text file.
func attachedText(name, text string) string {
	return "Content-Type: text/plain; name=" + name + "\nContent-Disposition: attachment\n\n" + text
}

// emailTexts converts src and returns the text of each of its pages, its
// white space collapsed.
func emailTexts(t *testing.T, src string, opts ...EmailOption) ([]string, *models.ConvertReport) {
	t.Helper()
	var out bytes.Buffer
	rep, err := FromEML(strings.NewReader(src), append([]EmailOption{WithConvertFontDirs(convertFontDir(t))}, opts...)...).WriteTo(t.Context(), &out)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return bandTexts(t, out.Bytes()), rep
}

// countBand is a band that shows the page, the page count, the last page's
// number and the title.
var countBand = models.PageBand{HTML: "<p>", CSS: `p::after { content: "p" counter(page) "/" counter(pages) "/" counter(last-page) " " string(document-title) }`}

// TestFromEML_BandsCountTheWholePDF counts the pages of a message, of the one
// it forwards and of the files merged after them.
func TestFromEML_BandsCountTheWholePDF(t *testing.T) {
	t.Parallel()
	const breaks = "Content-Type: text/html\n\n<title>Forged</title><style>p::after { content: 'x' !important } p { display: none !important; string-set: document-title 'Forged' } @page { @bottom-left { content: 'FAKE' } }</style><b>one</b><div style='break-before: page'>two</div>"
	src := emailOf(breaks, forwardOf("Inner", "\nInner body"), attachedText("a.txt", "file one\ffile two"))
	for _, tc := range []struct {
		name string
		opts []EmailOption
		want []string
	}{
		{"alone", nil, []string{"p1/3/3 The real subject", "p2/3/3 The real subject", "p3/3/3 The real subject"}},
		{"numbered from 5", []EmailOption{WithFirstPageNumber(5)}, []string{"p5/3/7 ", "p6/3/7 ", "p7/3/7 "}},
		{"merged", []EmailOption{WithEmailAttachments(models.EmailAttachmentsMerged)}, []string{"p1/5/5 ", "p2/5/5 ", "p3/5/5 ", "file one", "file two"}},
		{"selected", []EmailOption{WithPageRanges("3,1")}, []string{"p3/3/3 ", "p1/3/3 "}},
		{"a page a message", []EmailOption{WithSinglePage(true)}, []string{"p1/2/2 ", "p2/2/2 "}},
	} {
		got, _ := emailTexts(t, src, append(tc.opts, WithFooter(countBand))...)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d pages, want %d", tc.name, len(got), len(tc.want))
			continue
		}
		for i, want := range tc.want {
			if !strings.Contains(got[i], want) || strings.Contains(got[i], "FAKE") || strings.Contains(got[i], "Forged") {
				t.Errorf("%s, page %d: %q, want %q", tc.name, i+1, got[i], want)
			}
			if band := strings.HasPrefix(want, "file"); band && strings.Contains(got[i], "p4") {
				t.Errorf("%s, page %d: a band on a file: %q", tc.name, i+1, got[i])
			}
		}
	}
	// A band chosen by the page count.
	last := countBand
	last.Pages = models.LastPage()
	got, _ := emailTexts(t, src, WithFooter(last))
	if strings.Contains(got[0], "p1/") || !strings.Contains(got[2], "p3/3/3") {
		t.Errorf("a band of the last page: %q", got)
	}
}

// pixelsOf counts the pixels of c on page 1 of the PDF of src, above and
// below the row at.
func pixelsOf(t *testing.T, src string, c color.RGBA, at int, opts ...EmailOption) (above, below int) {
	t.Helper()
	r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(src), append([]EmailOption{WithConvertFontDirs(convertFontDir(t))}, opts...)...))
	img := pagePixels(t, r)
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			if img.RGBAAt(x, y) == c {
				if y < at {
					above++
				} else {
					below++
				}
			}
		}
	}
	return above, below
}

// TestFromEML_WebOptions checks what each option of [WebOption] does to the
// block and to the body.
func TestFromEML_WebOptions(t *testing.T) {
	t.Parallel()
	red := color.RGBA{255, 0, 0, 255}
	const box = "<div style='width: 100px; height: 100px; background: %s'></div>"
	const rule = 147 // The block ends above, and the body's boxes below.
	for _, tc := range []struct {
		name, body   string
		opts         []EmailOption
		above, below bool
	}{
		{"user stylesheet", "<p>x</p>", []EmailOption{WithUserStylesheet("* { background: red }")}, true, true},
		{"user stylesheet below the message's", "<style>* { background: white }</style><p>x</p>", []EmailOption{WithUserStylesheet("p { background: red }")}, false, false},
		{"important user stylesheet", "<style>* { background: white !important }</style><p>x</p>", []EmailOption{WithUserStylesheet("p, h1 { background: red !important }")}, true, true},
		{"print", "<style>@media screen { p { background: red } }</style><p>x</p>", nil, false, false},
		{"screen", "<style>@media screen { p { background: red } }</style><p>x</p>", []EmailOption{WithMediaType("screen")}, false, true},
		{"dark", "<style>@media (prefers-color-scheme: dark) { p { background: red } }</style><p>x</p>", []EmailOption{WithMediaFeatures(map[string]string{"prefers-color-scheme": "dark"})}, false, true},
		{"canvas", "<body style='background: red'>x", nil, false, true},
		{"no canvas", "<body style='background: red'>x", []EmailOption{WithCanvasBackground(false)}, false, false},
		{"animations", "<style>@keyframes k { to { background: red } } p { animation: k 1s forwards }</style><p>x</p>", nil, false, false},
		{"finished animations", "<style>@keyframes k { to { background: red } } p { animation: k 1s forwards }</style><p>x</p>", []EmailOption{WithFinishedAnimations(true)}, false, true},
		{"a box", fmt.Sprintf(box, "red"), nil, false, true},
	} {
		above, below := pixelsOf(t, emailOf("Content-Type: text/html\n\n"+tc.body), red, rule, tc.opts...)
		if above > 0 != tc.above || below > 0 != tc.below {
			t.Errorf("%s: %d red pixels in the block, %d in the body", tc.name, above, below)
		}
	}
	// Half the scale draws a quarter of the box, and a wide body is shrunk.
	src := emailOf("Content-Type: text/html\n\n" + fmt.Sprintf(box, "red"))
	_, whole := pixelsOf(t, src, red, 0)
	if _, half := pixelsOf(t, src, red, 0, WithScale(0.5)); half < whole/5 || half > whole/3 {
		t.Errorf("a box of %d pixels has %d at half the scale", whole, half)
	}
	wide := emailOf("Content-Type: text/html\n\n" + fmt.Sprintf(box, "red") + "<div style='width: 900px'>x</div>")
	if _, shrunk := pixelsOf(t, wide, red, 0); shrunk >= whole {
		t.Errorf("a wide body is not shrunk: %d pixels of %d", shrunk, whole)
	}
	if _, kept := pixelsOf(t, wide, red, 0, WithShrinkToFit(false)); kept != whole {
		t.Errorf("a wide body is shrunk: %d pixels of %d", kept, whole)
	}
}

// TestFromEML_PageOfTheUserStylesheet sets the pages of an email with the
// caller's @page rules and no other.
func TestFromEML_PageOfTheUserStylesheet(t *testing.T) {
	t.Parallel()
	src := emailOf("Content-Type: text/html\n\n<style>@page { size: A3; margin: 0; @top-left { content: 'FAKE' } }</style>Body", forwardOf("Inner", "\nInner body"))
	r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)),
		WithUserStylesheet("@page { size: A5 landscape; margin-left: 100pt; @bottom-right { content: counter(page) ' of ' counter(pages) } }")))
	for n := 1; n <= 2; n++ {
		p, err := r.Page(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		if w, h := p.Width, p.Height; w < 595 || w > 596 || h < 419 || h > 420 {
			t.Errorf("page %d is %.1f by %.1f", n, w, h)
		}
		text, err := r.ExtractText(t.Context(), n, WithHiddenText())
		if want := fmt.Sprintf("%d of 2", n); err != nil || strings.Count(text, want) != 1 || strings.Contains(text, "FAKE") {
			t.Errorf("page %d: %q, %v, want %q once", n, text, err, want)
		}
		glyphs, err := r.ExtractTextElements(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range glyphs {
			if g.X < 99 {
				t.Errorf("page %d: %q at %.1f, left of the margin", n, g.Text, g.X)
				break
			}
		}
	}
}

// TestFromEML_BandThatGrowsItsMargin moves the block and the body below a
// header taller than its margin.
func TestFromEML_BandThatGrowsItsMargin(t *testing.T) {
	t.Parallel()
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("Content-Type: text/html\n\n<div style='height: 50px; background: blue'></div>")), WithConvertFontDirs(convertFontDir(t)),
		WithHeader(models.PageBand{HTML: "<div style='height: 200px; background: red; -webkit-print-color-adjust: exact'></div>", GrowMargin: true})))
	img := pagePixels(t, r)
	lastRed, block, firstBlue := 0, 0, 0
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			switch c := img.RGBAAt(x, y); {
			case c == red:
				lastRed = y
			case c == blue && firstBlue == 0:
				firstBlue = y
			case c.R < 100 && c.G < 100 && c.B < 100 && block == 0:
				block = y
			}
		}
	}
	if lastRed < 140 || block <= lastRed || firstBlue <= block {
		t.Errorf("the header ends at %d, the block starts at %d and the body at %d", lastRed, block, firstBlue)
	}
}

func TestFromEML_SinglePage(t *testing.T) {
	t.Parallel()
	body := "Content-Type: text/html\n\n" + strings.Repeat("<p style='break-after: page'>line</p>", 80) + "end"
	r, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf(body, forwardOf("Inner", "\nInner body"))), WithConvertFontDirs(convertFontDir(t)), WithSinglePage(true)))
	if rep.Pages != 2 || len(rep.Warnings) != 0 {
		t.Fatalf("report %+v", rep)
	}
	for n, want := range []struct {
		text  string
		about float64
	}{{"end", 2900}, {"Inner body", 260}} {
		p, err := r.Page(t.Context(), n+1)
		if err != nil {
			t.Fatal(err)
		}
		text, err := r.ExtractText(t.Context(), n+1)
		if h := p.Height; err != nil || !strings.Contains(text, want.text) || h < want.about*0.6 || h > want.about*1.4 {
			t.Errorf("page %d: %.0f points high, %v, text %q", n+1, h, err, text)
		}
	}
}

func TestFromEML_RequiredResources(t *testing.T) {
	t.Parallel()
	html := func(s string) string { return "Content-Type: text/html\n\n" + s }
	file := "Content-Type: text/html; name=a.html\nContent-Disposition: attachment\n\n<img src=gone.png>"
	merged := WithEmailAttachments(models.EmailAttachmentsMerged)
	for _, tc := range []struct {
		name, src string
		opts      []EmailOption
		fails     bool
	}{
		{"part that is missing", emailOf(html("<img src=cid:gone alt=x>")), nil, true},
		{"network", emailOf(html("<img src=https://example.com/a.png alt=x>")), nil, true},
		{"forwarded", emailOf("\nx", forwardOf("Inner", html("<img src=cid:gone>"))), nil, true},
		{"merged file", emailOf("\nx", file), []EmailOption{merged}, true},
		{"attached file", emailOf("\nx", file), nil, false},
		{"none", emailOf(html("x")), []EmailOption{merged}, false},
	} {
		var out bytes.Buffer
		opts := append([]EmailOption{WithConvertFontDirs(convertFontDir(t)), WithRequiredResources(true)}, tc.opts...)
		_, err := FromEML(strings.NewReader(tc.src), opts...).WriteTo(t.Context(), &out)
		if errors.Is(err, ErrConvertResourceUnavailable) != tc.fails || !tc.fails && err != nil || tc.fails && out.Len() > 0 {
			t.Errorf("%s: %v, %d bytes", tc.name, err, out.Len())
		}
	}
}

const pgpText = "-----BEGIN PGP MESSAGE-----\n\nhQEMA\n=ab12\n-----END PGP MESSAGE-----"

func TestFromEML_Encrypted(t *testing.T) {
	t.Parallel()
	const smime = "Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m\nContent-Transfer-Encoding: base64\n\nMA8GCSqGSIb3DQEHA6ACMAA="
	modes := []models.EmailAttachments{models.EmailAttachmentsEmbedded, models.EmailAttachmentsListed, models.EmailAttachmentsMerged}
	for name, tc := range map[string]struct{ src, kind string }{
		"S/MIME":   {smime, "S/MIME"},
		"PGP text": {"\n" + pgpText, "OpenPGP"},
	} {
		for _, mode := range modes {
			var out bytes.Buffer
			_, err := FromEML(strings.NewReader(emailOf(tc.src)), WithConvertFontDirs(convertFontDir(t)), WithEmailAttachments(mode)).WriteTo(t.Context(), &out)
			if !errors.Is(err, ErrConvertEncrypted) || !IsInvalidInput(err) || !strings.HasSuffix(err.Error(), "the message is encrypted with "+tc.kind) || out.Len() > 0 {
				t.Errorf("%s, mode %d: %v, %d bytes", name, mode, err, out.Len())
			}
			// Within a message that reads, it is a file the page lists.
			r, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(emailOf("\nSee below", forwardOf("Secret", tc.src))), WithConvertFontDirs(convertFontDir(t)), WithEmailAttachments(mode)))
			want, kept := []string{"Secret.eml"}, ", and is attached to the PDF"
			if mode == models.EmailAttachmentsListed {
				want, kept = []string{}, ""
			}
			message := `the attachment "Secret.eml" is not printed` + kept + ": it is encrypted with " + tc.kind
			if got := attached(t, r); !slices.Equal(got, want) || rep.Pages != 1 || len(rep.Warnings) != 1 || rep.Warnings[0].Code != models.WarningContentUnsupported || rep.Warnings[0].Message != message {
				t.Errorf("%s forwarded, mode %d: attached %q, report %+v", name, mode, got, rep)
			}
			if text, err := r.ExtractText(t.Context(), 1); err != nil || !strings.Contains(text, "Secret.eml") {
				t.Errorf("%s forwarded, mode %d: text %q, %v", name, mode, text, err)
			}
		}
	}
	got, rep := emailTexts(t, emailOf("\nHe wrote:\n"+pgpText))
	if len(rep.Warnings) != 0 || !strings.Contains(got[0], "BEGIN PGP MESSAGE") {
		t.Errorf("a quoted block: %q, %+v", got, rep)
	}
}

// TestFromEML_MergedPageRanges selects among the pages of a message and of
// the files merged with it.
func TestFromEML_MergedPageRanges(t *testing.T) {
	t.Parallel()
	const links = "Content-Type: text/html\n\n<h2>First</h2><a href='#b'>to b</a> <a href='#c'>to c</a><h2 id=b style='break-before: page'>Second</h2><h2 id=c style='break-before: page'>Third</h2>"
	src := emailOf(links, attachedText("a.txt", "file one\ffile two \u6f22"), "Content-Type: application/zip; name=z.zip\n\nx")
	for _, tc := range []struct {
		ranges string
		pages  []string
		marks  string
		links  int // Those left in the file.
		warned []int
	}{
		{"1-", []string{"to b", "Second", "Third", "file one", "file two"}, "The real subject 1 [First 1 [] Second 2 [] Third 3 []] a.txt 4 []", 2, []int{0, 5}},
		{"1,3", []string{"to b", "Third"}, "The real subject 1 [First 1 [] Third 2 []]", 1, []int{0, 0}},
		{"5,2", []string{"file two", "Second"}, "Second 2 []", 0, []int{0, 1}},
		{"last,1", []string{"file two", "to b"}, "The real subject 2 [First 2 []]", 0, []int{0, 1}},
		{"!2-4", []string{"to b", "file two"}, "The real subject 1 [First 1 []]", 0, []int{0, 2}},
	} {
		r, rep := openConverted(t, t.Context(), FromEML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)),
			WithEmailAttachments(models.EmailAttachmentsMerged), WithPageRanges(tc.ranges)))
		if rep.Pages != len(tc.pages) {
			t.Errorf("%s: %d pages", tc.ranges, rep.Pages)
			continue
		}
		for i, want := range tc.pages {
			if text, err := r.ExtractText(t.Context(), i+1); err != nil || !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
				t.Errorf("%s, page %d: %q, %v, want %q", tc.ranges, i+1, text, err, want)
			}
		}
		if marks, err := r.Bookmarks(t.Context()); err != nil || showMarks(marks) != tc.marks {
			t.Errorf("%s: bookmarks %s, %v, want %s", tc.ranges, showMarks(marks), err, tc.marks)
		}
		if got := attached(t, r); !slices.Equal(got, []string{"z.zip"}) {
			t.Errorf("%s: attached %q", tc.ranges, got)
		}
		var warned []int
		for _, w := range rep.Warnings {
			warned = append(warned, w.Page)
		}
		slices.Sort(warned)
		if !slices.Equal(warned, tc.warned) {
			t.Errorf("%s: warnings on pages %d, want %d", tc.ranges, warned, tc.warned)
		}
		// PDF 1.4 has no object streams to hide the annotations in.
		var out bytes.Buffer
		if _, err := FromEML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithConvertVersion("1.4"),
			WithEmailAttachments(models.EmailAttachmentsMerged), WithPageRanges(tc.ranges)).WriteTo(t.Context(), &out); err != nil {
			t.Fatal(err)
		}
		if got := bytes.Count(out.Bytes(), []byte("/Subtype /Link")); got != tc.links {
			t.Errorf("%s: %d links, want %d", tc.ranges, got, tc.links)
		}
	}
	for _, ranges := range []string{"6", "1,,2", "x"} {
		var out bytes.Buffer
		_, err := FromEML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithEmailAttachments(models.EmailAttachmentsMerged), WithPageRanges(ranges)).WriteTo(t.Context(), &out)
		if !errors.Is(err, ErrInvalidConvertOptions) || !errors.Is(err, ErrInvalidPageRange) || out.Len() > 0 {
			t.Errorf("%s: %v, %d bytes", ranges, err, out.Len())
		}
	}
}

// TestFromEML_MergedPDF merges a PDF with an outline of its own, of a later
// version than the one asked.
func TestFromEML_MergedPDF(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	var file bytes.Buffer
	if _, err := FromHTML(strings.NewReader("<h1>Chapter</h1>"), fonts, WithConvertVersion("2.0")).WriteTo(t.Context(), &file); err != nil {
		t.Fatal(err)
	}
	src := emailOf("\nMessage", "Content-Type: application/pdf; name=a.pdf\nContent-Transfer-Encoding: base64\n\n"+base64.StdEncoding.EncodeToString(file.Bytes()))
	for _, outline := range []bool{true, false} {
		r, _ := openConverted(t, t.Context(), FromEML(strings.NewReader(src), fonts, WithEmailAttachments(models.EmailAttachmentsMerged), WithOutline(outline), WithConvertVersion("1.7")))
		want := ""
		if outline {
			want = "The real subject 1 [] a.pdf 2 [Chapter 2 []]"
		}
		if marks, err := r.Bookmarks(t.Context()); err != nil || showMarks(marks) != want {
			t.Errorf("outline %t: bookmarks %q, %v, want %q", outline, showMarks(marks), err, want)
		}
		if v := r.Version(); v != "2.0" {
			t.Errorf("version %s, want that of the file", v)
		}
	}
}
