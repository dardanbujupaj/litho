package pdf

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_OneOutcomeAcrossFormats runs the same situation through every
// constructor: the error is the same, and it is the caller's or the host's
// alike.
func TestConvert_OneOutcomeAcrossFormats(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	sources := map[testFormat][]byte{
		formatText:     []byte("one\ftwo"),
		formatHTML:     []byte("one<p style='break-before: page'>two"),
		formatMarkdown: []byte("one\n\n<p style='break-before: page'>two</p>"),
		formatDOCX:     testDOCX(t),
		formatXLSX:     testXLSX(t),
		formatPPTX:     testPPTX(t),
		formatCSV:      []byte("a,b\n1,2\n"),
		formatEPUB:     testBook(t),
		formatEML:      []byte(emailOf("Content-Type: text/html\n\none<p style='break-before: page'>two")),
		formatMSG: cfbtest.Build(t, 3, []cfbtest.Entry{
			{Name: "__properties_version1.0", Data: make([]byte, 32)},
			{Name: "__substg1.0_0037001E", Data: []byte("Subject")},
			{Name: "__substg1.0_10130102", Data: []byte("one<p style='break-before: page'>two")},
		}),
	}
	lenient := []testFormat{formatText, formatHTML, formatMarkdown, formatCSV} // Any bytes are a source of these.
	for format, src := range sources {
		for name, tc := range map[string]struct {
			src  []byte
			opts []ConvertOption
			want error
			host bool
		}{
			"converts":           {src: src},
			"another format":     {src: []byte("\x00\x01 no such document"), want: ErrConvertMalformed},
			"nothing":            {want: ErrConvertMalformed},
			"past the input":     {src: src, opts: []ConvertOption{WithConvertLimits(models.Limits{MaxConvertInputBytes: 1, MaxConvertOutputBytes: 1})}, want: ErrConvertInputTooLarge},
			"no font":            {src: src, opts: []ConvertOption{WithConvertFontDirs(t.TempDir())}, want: ErrConvertNoFonts, host: true},
			"no such page":       {src: src, opts: []ConvertOption{WithPageRanges("99")}, want: ErrInvalidPageRange},
			"no such version":    {src: src, opts: []ConvertOption{WithConvertVersion("3.0")}, want: ErrInvalidConvertOptions},
			"no such language":   {src: src, opts: []ConvertOption{WithDefaultLanguage("not a tag")}, want: ErrInvalidConvertOptions},
			"no such paper":      {src: src, opts: []ConvertOption{WithPaper(models.Paper{Width: 1, Height: 1})}, want: ErrInvalidPageSize},
			"limit out of range": {src: src, opts: []ConvertOption{WithConvertLimits(models.Limits{MaxConvertPages: -1})}, want: ErrInvalidLimits},
			"small budget":       {src: src, opts: []ConvertOption{WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 1})}, want: ErrConvertMemoryBudget},
		} {
			if slices.Contains(lenient, format) && (name == "another format" || name == "nothing" && format != formatCSV) {
				tc.want = nil
			}
			var out bytes.Buffer
			_, err := fromFormat(format, bytes.NewReader(tc.src), append([]ConvertOption{fonts}, tc.opts...)...).WriteTo(t.Context(), &out)
			switch {
			case !errors.Is(err, tc.want), err != nil && tc.want == nil:
				t.Errorf("%s, %s: %v, want %v", format, name, err, tc.want)
			case err != nil && IsInvalidInput(err) == tc.host:
				t.Errorf("%s, %s: %v, the caller's: %t", format, name, err, !tc.host)
			case err != nil && out.Len() > 0:
				t.Errorf("%s, %s: %d bytes written", format, name, out.Len())
			}
		}
		// A second run, and the options a source has no use for.
		c := fromFormat(format, bytes.NewReader(src), fonts)
		var plain, dated bytes.Buffer
		if _, err := c.WriteTo(t.Context(), &plain); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if _, err := c.WriteTo(t.Context(), &dated); !errors.Is(err, ErrConversionReused) {
			t.Errorf("%s: a second run: %v", format, err)
		}
		if _, err := fromFormat(format, bytes.NewReader(src), fonts, WithDate(time.Unix(1e9, 0)), WithSourceFileName("x.bin"), WithStrictLimits()).WriteTo(t.Context(), &dated); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if format != formatCSV && !bytes.Equal(plain.Bytes(), dated.Bytes()) { // The name is that of its sheet.
			t.Errorf("%s: a date or a file name no field shows changes the PDF", format)
		}
		// The language a source does not name.
		var french bytes.Buffer
		if _, err := fromFormat(format, bytes.NewReader(src), fonts, WithDefaultLanguage("fr"), WithConvertVersion("1.4")).WriteTo(t.Context(), &french); err != nil || format != formatEPUB && !bytes.Contains(french.Bytes(), []byte("/Lang (fr)")) { // The book names its own.
			t.Errorf("%s: %v, the default language is not the document's", format, err)
		}
	}
}
