package textfile_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/textfile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// pipe is a reader that does not seek.
type pipe struct{ io.Reader }

// open reads the whole text of src through [textfile.Open].
func open(t *testing.T, src io.Reader, locale models.Locale, o office.SourceOptions) (string, *textfile.Text) {
	t.Helper()
	text, err := textfile.Open(context.Background(), src, locale, o)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := text.Close(); err != nil {
		t.Fatal(err)
	}
	return string(data), text
}

// TestEncodings reads one text of each encoding the package tells, whole,
// from a seekable file and from a pipe a byte at a time.
func TestEncodings(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		data   string
		locale models.Locale
		want   string
		// guessed is a part of the warning, "" for none.
		guessed string
	}{
		{name: "empty"},
		{name: "ASCII", data: "abc\r\n", want: "abc\r\n"},
		{name: "UTF-8", data: "café €", want: "café €"},
		{name: "UTF-8 of another locale", data: "café", locale: models.LocaleRuRU, want: "café"},
		{name: "UTF-8 mark", data: "\xef\xbb\xbfcafé", want: "café"},
		{name: "UTF-8 mark alone", data: "\xef\xbb\xbf"},
		{name: "part of a mark", data: "\xef\xbb", want: "ï»", guessed: "outside ASCII"},
		{name: "UTF-16 LE", data: "\xff\xfec\x00\xe9\x00\x3d\xd8\x00\xde", want: "cé😀"},
		{name: "UTF-16 BE", data: "\xfe\xff\x00c\x00\xe9", want: "cé"},
		{name: "UTF-16 cut", data: "\xff\xfec\x00\xe9", want: "c\uFFFD"},
		{name: "UTF-16 LE without a mark", data: "c\x00\xe9\x00 \x00\x1f\x04@\x04\n\x00", want: "cé Пр\n", guessed: "names no encoding, and is read as UTF-16"},
		{name: "UTF-16 BE without a mark", data: "\x04\x1f\x04@\x048\x00\n", want: "При\n", guessed: "read as UTF-16"},
		{name: "UTF-16 without a mark, cut", data: "a\x00b\x00\n\x00c", want: "ab\n\uFFFD", guessed: "read as UTF-16"},
		{name: "ASCII with a zero", data: "one two\x00\n", want: "one two\x00\n"},
		{name: "zeros at the end", data: "a line\n\x00\x00\x00\x00\x00\x00\x00", want: "a line\n\x00\x00\x00\x00\x00\x00\x00"},
		{name: "UTF-8 with a byte of another encoding", data: "naïve café \xe9", want: "naïve café \uFFFD", guessed: "UTF-8, but 1 of its bytes"},
		{name: "UTF-8 cut, of another locale", data: "Привет, ми\xd1", locale: models.LocaleRuRU, want: "Привет, ми\uFFFD", guessed: "UTF-8, but 1 of its bytes"},
		{name: "UTF-8 mark with bytes of another encoding", data: "\xef\xbb\xbfa\xe9\xe8", want: "a\uFFFD\uFFFD", guessed: "UTF-8, but 2 of its bytes"},
		{name: "Windows-1252", data: "caf\xe9 \x80", want: "café €", guessed: "if some characters are wrong"},
		{name: "Windows-1252 at the last byte", data: strings.Repeat("a", 200<<10) + "\xe9", want: strings.Repeat("a", 200<<10) + "é", guessed: "if some characters are wrong"},
		{name: "French locale", data: "caf\xe9", locale: models.LocaleFrFR, want: "café", guessed: "if some characters are wrong"},
		{name: "Cyrillic without a locale", data: "\xcf\xf0\xe8\xe2\xe5\xf2", want: "Ïðèâåò", guessed: "give the locale"},
		{name: "Cyrillic", data: "\xcf\xf0\xe8\xe2\xe5\xf2", locale: models.LocaleRuRU, want: "Привет"},
		{name: "Polish", data: "\xbf\xf3\xb3w", locale: models.LocalePlPL, want: "żółw"},
		{name: "Greek", data: "\xc5\xeb", locale: models.LocaleElGR, want: "Ελ"},
		{name: "Turkish", data: "\xfe\xf0", locale: models.LocaleTrTR, want: "şğ"},
		{name: "Hebrew", data: "\xf9\xec", locale: models.LocaleHeIL, want: "של"},
		{name: "Arabic", data: "\xe3\xd1", locale: models.LocaleArEG, want: "مر"},
		{name: "Lithuanian", data: "\xeb\xfe", locale: models.LocaleLtLT, want: "ėž"},
		{name: "Vietnamese", data: "\xf0", locale: models.LocaleViVN, want: "đ"},
		{name: "Thai", data: "\xe4\xb7\xc2", locale: models.LocaleThTH, want: "ไทย"},
		{name: "Serbian in Latin script", data: "\x9a", locale: "sr-Latn-RS", want: "š"},
		{name: "Serbian", data: "\xef", locale: models.LocaleSrRS, want: "п"},
		{name: "Japanese", data: "\x93\xfa\x96\x7b", locale: models.LocaleJaJP, want: "日本"},
		{name: "Korean", data: "\xc7\xd1\xb1\xdb", locale: models.LocaleKoKR, want: "한글"},
		{name: "Simplified Chinese", data: "\xd6\xd0\xce\xc4", locale: models.LocaleZhCN, want: "中文"},
		{name: "Traditional Chinese", data: "\xa4\xa4\xa4\xe5", locale: models.LocaleZhTW, want: "中文"},
		{name: "not Japanese", data: "abcd\x80 \xff", locale: models.LocaleJaJP, want: "abcd€ ÿ", guessed: "nor Shift_JIS, the code page of the locale ja-JP"},
		{name: "Japanese cut", data: "abcd\x93", locale: models.LocaleJaJP, want: "abcd“", guessed: "nor Shift_JIS"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, warnings, err := textfile.Decode(context.Background(), []byte(tt.data), tt.locale)
			if err != nil || got != tt.want {
				t.Errorf("Decode = %q, %v, want %q", got, err, tt.want)
			}
			if tt.guessed == "" && len(warnings) > 0 {
				t.Errorf("warnings %+v, want none", warnings)
			}
			if tt.guessed != "" && (len(warnings) != 1 || warnings[0].Code != warn.EncodingGuessed || !strings.Contains(warnings[0].Message, tt.guessed)) {
				t.Errorf("warnings %+v, want one about %q", warnings, tt.guessed)
			}
			for name, src := range map[string]io.Reader{
				"seeker": strings.NewReader(tt.data),
				"pipe":   pipe{iotest.OneByteReader(strings.NewReader(tt.data))},
			} {
				got, text := open(t, src, tt.locale, office.SourceOptions{Hold: 1 << 10, Dir: t.TempDir()})
				if got != tt.want || len(text.Warnings) != len(warnings) {
					t.Errorf("%s: %d bytes with %d warnings, want %d with %d", name, len(got), len(text.Warnings), len(tt.want), len(warnings))
				}
			}
		})
	}
}

// TestOpen_KeepsThePlace checks that a source read from its middle is
// read from there again.
func TestOpen_KeepsThePlace(t *testing.T) {
	t.Parallel()
	src := strings.NewReader("skipped rest \xe9")
	if _, err := src.Seek(8, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if got, _ := open(t, src, "", office.SourceOptions{}); got != "rest é" {
		t.Errorf("text %q", got)
	}
}

// TestOpen_Spools checks that a source that does not seek lies in a temp file
// past the hold, which Close removes.
func TestOpen_Spools(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	text, err := textfile.Open(context.Background(), pipe{strings.NewReader(strings.Repeat("a", 5000))}, "", office.SourceOptions{Hold: 1000, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("%d temp files, %v, want one", len(files), err)
	}
	if err := text.Close(); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Errorf("%d temp files left, %v", len(files), err)
	}
}

// cutSource is a seekable source whose reads fail, from the pass after good
// ones on, with an error that wraps io.EOF once half its bytes are read. A
// lost one ends there instead, as a file cut short between two passes does.
type cutSource struct {
	*strings.Reader
	good int
	lost bool
}

func (c *cutSource) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		c.good--
	}
	return c.Reader.Seek(offset, whence)
}

func (c *cutSource) Read(p []byte) (int, error) {
	at := c.Size() - int64(c.Len())
	if c.good >= 0 {
		return c.Reader.Read(p)
	}
	if left := c.Size()/2 - at; left > 0 {
		return c.Reader.Read(p[:min(int64(len(p)), left)])
	}
	if c.lost {
		return 0, io.EOF
	}
	return 0, fmt.Errorf("the disk was removed: %w", io.EOF)
}

// TestOpen_FailsOnASourceThatStopsEarly checks that no pass over a source
// takes a read error that wraps io.EOF, or a file that lost bytes since the
// pass before, for the end of the text.
func TestOpen_FailsOnASourceThatStopsEarly(t *testing.T) {
	t.Parallel()
	read := func(src io.Reader) error {
		text, err := textfile.Open(context.Background(), src, "", office.SourceOptions{})
		if err != nil {
			return err
		}
		_, err = io.ReadAll(text)
		return err
	}
	for _, s := range []string{"ab", strings.Repeat("a", 3000), strings.Repeat("a", 3000) + "\xe9"} {
		for good := range 4 {
			c := &cutSource{Reader: strings.NewReader(s), good: good}
			if err := read(c); c.good < 0 && !errors.Is(err, io.EOF) {
				t.Errorf("%d bytes, %d good passes: error %v, want that of the read", len(s), good, err)
			}
		}
		if err := read(&cutSource{Reader: strings.NewReader(s), good: 1, lost: true}); len(s) < 3001 && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%d bytes cut before the last pass: error %v, want io.ErrUnexpectedEOF", len(s), err)
		}
	}
}

func TestOpen_Refusals(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]io.Reader{"seeker": strings.NewReader("abcde"), "pipe": pipe{strings.NewReader("abcde")}} {
		if _, err := textfile.Open(context.Background(), src, "", office.SourceOptions{MaxBytes: 4}); !errors.Is(err, limits.ErrInputTooLarge) {
			t.Errorf("%s: %v, want ErrInputTooLarge", name, err)
		}
	}
	failed := errors.New("no more")
	if _, err := textfile.Open(context.Background(), pipe{iotest.ErrReader(failed)}, "", office.SourceOptions{}); !errors.Is(err, failed) {
		t.Errorf("a source that does not read: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := textfile.Open(ctx, strings.NewReader("a"), "", office.SourceOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
