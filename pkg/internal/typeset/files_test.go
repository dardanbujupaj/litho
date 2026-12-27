package typeset_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func fileOf(name, data string) typeset.File {
	return typeset.File{Name: name, MIMEType: "text/plain", Size: int64(len(data)), Open: func(context.Context) (io.Reader, error) {
		return strings.NewReader(data), nil
	}}
}

func TestWrite_Files(t *testing.T) {
	write := func(version typeset.Version, files ...typeset.File) []byte {
		var out bytes.Buffer
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100}}, Files: files}
		if err := typeset.Write(context.Background(), doc, &out, typeset.Options{Version: version}); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	out := write(typeset.Version14, fileOf("b.txt", "two"), fileOf("été.txt", "x"), fileOf("a.txt", "one"))
	for _, want := range []string{"/EmbeddedFiles", "/Subtype /text#2Fplain", "/Size 3"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("no %s in the file", want)
		}
	}
	if bytes.Contains(out, []byte("/UF")) {
		t.Error("a PDF 1.4 file has a UF entry")
	}
	described := fileOf("a.txt", "one")
	described.Desc = "a.txt (3 bytes)"
	for version, want := range map[typeset.Version]bool{typeset.Version14: false, typeset.Version15: false, typeset.Version16: true, typeset.Version17: true, typeset.Version20: true} {
		if got := bytes.Contains(objects(t, write(version, described)), []byte("/Desc (a.txt \\(3 bytes\\))")); got != want {
			t.Errorf("PDF %s: described %v, want %v", version, got, want)
		}
	}
	if !bytes.Equal(out, write(typeset.Version14, fileOf("b.txt", "two"), fileOf("été.txt", "x"), fileOf("a.txt", "one"))) {
		t.Error("two writes differ")
	}
	if bytes.Equal(write(typeset.Version14, fileOf("a", "1")), write(typeset.Version14, fileOf("a", "2"))) {
		t.Error("two files give one document")
	}
}

// TestWrite_FilesKeepTheirBytes writes files on each side of what decides how
// a stream is made, in memory and through the spool: the document is the same,
// and holds each file's bytes.
func TestWrite_FilesKeepTheirBytes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	noise := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return string(b)
	}
	words := strings.Repeat("some words ", 1<<16)
	for name, tc := range map[string]struct {
		data       string
		compressed bool
		opened     int
	}{
		"empty":                      {"", false, 1},
		"short":                      {"abc", false, 1},
		"text":                       {words, true, 1},
		"noise":                      {noise(300 << 10), false, 1},
		"short noise":                {noise(20 << 10), false, 2},
		"noise that ends in text":    {noise(200<<10) + words, false, 1},
		"text that ends in noise":    {words[:140<<10] + noise(1<<20), true, 1},
		"a little text, then noise":  {words[:10000] + noise(1<<20), true, 1},
		"as long as what is probed":  {words[:128<<10], true, 1},
		"a byte past what is probed": {words[:128<<10+1], true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			opened := 0
			write := func(spool int64) []byte {
				opened = 0
				f := typeset.File{Name: "f", Size: int64(len(tc.data)), Open: func(context.Context) (io.Reader, error) {
					opened++
					return iotest.HalfReader(strings.NewReader(tc.data)), nil
				}}
				var out bytes.Buffer
				doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100}}, Files: []typeset.File{f}}
				if err := typeset.Write(t.Context(), doc, &out, typeset.Options{Version: typeset.Version14, Spool: spool, TempDir: t.TempDir()}); err != nil {
					t.Fatal(err)
				}
				return out.Bytes()
			}
			held := write(-1)
			if !bytes.Equal(held, write(0)) {
				t.Error("the bytes written through the spool differ")
			}
			if opened != tc.opened {
				t.Errorf("read %d times, want %d", opened, tc.opened)
			}
			at := bytes.Index(held, []byte("/Type /EmbeddedFile"))
			start := bytes.Index(held[at:], []byte("stream\r\n")) + at + len("stream\r\n")
			head := held[bytes.LastIndex(held[:at], []byte(" obj")):start]
			got := []byte(nil)
			if tc.compressed != bytes.Contains(head, []byte("/FlateDecode")) {
				t.Fatalf("stream of %s, want compressed %v", head, tc.compressed)
			}
			if tc.compressed {
				z, err := zlib.NewReader(bytes.NewReader(held[start:]))
				if err != nil {
					t.Fatal(err)
				}
				if got, err = io.ReadAll(z); err != nil {
					t.Fatal(err)
				}
			} else {
				got = held[start : start+len(tc.data)]
			}
			if string(got) != tc.data {
				t.Errorf("%d bytes that are not the %d of the file", len(got), len(tc.data))
			}
		})
	}
}

func TestWrite_FilesRefused(t *testing.T) {
	failing := errors.New("failing")
	many := slices.Repeat([]typeset.File{fileOf("a", "")}, typeset.MaxFiles+1)
	for name, tc := range map[string]struct {
		files []typeset.File
		want  error
	}{
		"no name":              {[]typeset.File{fileOf("", "x")}, typeset.ErrInvalidFile},
		"one name":             {[]typeset.File{fileOf("a", "x"), fileOf("a", "y")}, typeset.ErrInvalidFile},
		"no content":           {[]typeset.File{{Name: "a"}}, typeset.ErrInvalidFile},
		"too many":             {many, typeset.ErrLimitExceeded},
		"shorter than it says": {[]typeset.File{{Name: "a", Size: 9, Open: fileOf("a", "x").Open}}, io.ErrUnexpectedEOF},
		"longer than it says":  {[]typeset.File{{Name: "a", Size: 200 << 10, Open: fileOf("a", strings.Repeat("x", 300<<10)).Open}}, typeset.ErrInvalidFile},
		"a read fail":          {[]typeset.File{{Name: "a", Open: func(context.Context) (io.Reader, error) { return nil, failing }}}, failing},
	} {
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100}}, Files: tc.files}
		if err := typeset.Write(context.Background(), doc, &bytes.Buffer{}, typeset.Options{}); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}
