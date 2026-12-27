package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestZipParts_StartsABookWithItsMediaType pins that a book's first entry is
// its media type, stored, which a reader finds at a fixed offset (EPUB 3.3,
// 4.3.3), and that its twin is none of its parts.
func TestZipParts_StartsABookWithItsMediaType(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		mimetypePart:             "application/epub+zip",
		"META-INF/container.xml": "<container/>",
		"twin/index.html":        "<p>Twin</p>",
	})
	data, err := buildDocument(dir, bookFormat, "book")
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte("mimetypeapplication/epub+zip"); !bytes.HasPrefix(data[min(30, len(data)):], want) {
		t.Errorf("the book starts with %q", data[:min(60, len(data))])
	}
	if bytes.Contains(data, []byte("twin/")) {
		t.Error("the twin is in the book")
	}
}

func TestBuiltExt(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ format, name, want string }{
		{"docx", "msg-note", "docx"},
		{bookFormat, "hostile-toc-deep", "epub"},
		{mailFormat, "forwarded", "eml"},
		{mailFormat, "msg-forwarded", "msg"},
		{mailFormat, "hostile-script", "eml"},
		{mailFormat, "hostile-msg-encrypted", "msg"},
	} {
		if got := builtExt(tc.format, tc.name); got != tc.want {
			t.Errorf("%s in a corpus of %s: %s, want %s", tc.name, tc.format, got, tc.want)
		}
	}
}

// TestBuildMail_WritesWhatTheDescriptionSays converts an item built from a
// description and looks for each piece of it in the text of the PDF.
func TestBuildMail_WritesWhatTheDescriptionSays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		mailItem: `{"subject": "Паром", "from": {"name": "Анна", "email": "anna@example.com"}, "to": [{"name": "Ben Holt", "email": "ben@example.com"}],
			"bcc": [{"name": "Hidden", "email": "hidden@example.com"}], "sent": "2026-03-03T13:05:00Z", "codepage": 1251, "html": "body.html",
			"attachments": [{"file": "seats.txt", "type": "text/plain"}, {"item": "inner"}]}`,
		"body.html":         `<meta charset="windows-1251"><p>Семь часов</p>`,
		"seats.txt":         "12, 13",
		"inner/" + mailItem: `{"subject": "Inner item", "from": {"name": "Zoe Ray", "email": "zoe@example.com"}, "sent": "2026-03-02T09:30:00Z", "rtf": "body.rtf"}`,
		"inner/body.rtf":    `{\rtf1 Kept as rich text}`,
	})
	data, err := buildMail(dir, "msg")
	if err != nil {
		t.Fatal(err)
	}
	fonts := filepath.Join("..", "..", "testdata", "fonts", "gotenberg")
	if _, err := os.Stat(fonts); err != nil {
		t.Skipf("no fixture fonts: %v", err)
	}
	doc := filepath.Join(t.TempDir(), "note.msg")
	if err := os.WriteFile(doc, data, 0o600); err != nil {
		t.Fatal(err)
	}
	res := convertOne(t.Context(), doc, []string{fonts}, textChecks{
		forbid: []string{"Hidden"}, // a blind copy
		require: []string{"Паром", "Анна <anna@example.com>", "Ben Holt <ben@example.com>", "Tuesday, March 3, 2026, 1:05 PM UTC",
			"seats.txt", "Inner item.msg", "Семь часов", "Zoe Ray", "Kept as rich text"},
	}, new(atomic.Int64))
	if res.Result != "pdf" || len(res.Leaked)+len(res.Missing) > 0 {
		t.Errorf("%s %s: the PDF lacks %q and holds %q", res.Result, res.Detail, res.Missing, res.Leaked)
	}
}

// TestCopyTwin_FailsWithoutAReference pins that no source of a corpus
// Chromium judges is left unscored: each has a twin, which gets the corpus's
// style sheet, or names the fixture that does.
func TestCopyTwin_FailsWithoutAReference(t *testing.T) {
	t.Parallel()

	src, out := t.TempDir(), t.TempDir()
	corpus := t.TempDir()
	sheet := filepath.Join(corpus, twinSheet)
	writeFiles(t, corpus, map[string]string{twinSheet: "p {}"})
	writeFiles(t, out, map[string]string{"note.eml": ""})
	if err := copyTwin(sheet, src, out); err == nil {
		t.Error("a source without a twin builds")
	}
	writeFiles(t, src, map[string]string{"twin/index.html": "<p>Twin</p>"})
	if err := copyTwin(sheet, src, out); err != nil {
		t.Fatal(err)
	}
	if got := referenceSource(out); got != filepath.Join(out, "twin") {
		t.Errorf("the reference is built from %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(out, "twin", twinSheet)); err != nil || string(got) != "p {}" { //nolint:gosec // a file of the test's directory
		t.Errorf("style sheet %q, %v", got, err)
	}
}
