package pdf

import (
	"bytes"
	"context"
	"crypto/aes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/models"
)

// The texts of the document [encryptedLayout.build] writes.
const (
	layoutPageText = "whole blocks"
	layoutFileText = "attached\nfile\n"
	layoutXMP      = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`
)

// encryptedLayout is how one stream of an encrypted document is laid out in
// the file: what its /Length says and what stands between its data and the
// endstream keyword.
type encryptedLayout struct {
	alg models.EncryptAlgorithm
	// stream is the stream laid out so: "page", "file", "xmp" or "objects",
	// the object stream that holds the page. The others keep an exact /Length.
	stream string
	// length returns the /Length entry of n bytes of data, "" for none. A
	// value of "9 0 R" names an object that holds indirect(n).
	length   func(n int) string
	indirect func(n int) int
	marker   string
	// tail is what the enciphered data ends with.
	tail string
	// pad returns the n bytes that fill the last block, PKCS#7 padding when
	// nil.
	pad func(n int) string
}

// build writes a document of one page, one attachment and one XMP packet
// that opens without a password.
func (l encryptedLayout) build(t testing.TB) []byte {
	t.Helper()
	ctx := context.Background()
	id := []byte("0123456789abcdef")
	enc, encDict, err := crypto.NewEncryptor(models.EncryptConfig{OwnerPassword: "o", Algorithm: l.alg, Permissions: -1}, id)
	if err != nil {
		t.Fatal(err)
	}
	str := func(num int, s string) string {
		b, err := enc.EncryptFunc(num, 0)([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("<%x>", b)
	}
	lengthHeld := 0
	stream := func(num int, name, entries, data string) string {
		length, marker, tail := strconv.Itoa, "\n", ""
		if name == l.stream {
			length, marker, tail = l.length, l.marker, l.tail
		}
		encrypt := enc.StreamEncryptFunc(num, 0, ast.PdfDict{})
		padded := name == l.stream && l.pad != nil
		if padded {
			data += l.pad(aes.BlockSize - len(data)%aes.BlockSize)
		}
		var b []byte
		for {
			var err error
			if b, err = encrypt([]byte(data)); err != nil {
				t.Fatal(err)
			}
			if padded {
				// The block of padding encrypt adds after whole blocks.
				b = b[:len(b)-aes.BlockSize]
			}
			if strings.HasSuffix(string(b), tail) {
				break
			}
		}
		if name == l.stream && l.indirect != nil {
			lengthHeld = l.indirect(len(b))
		}
		if v := length(len(b)); v != "" {
			entries += " /Length " + v
		}
		return fmt.Sprintf("<< %s >>\nstream\n%s%sendstream", entries, b, marker)
	}

	const page = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>"
	var encrypt bytes.Buffer
	if _, err := writer.Serialize(ctx, &encrypt, encDict); err != nil {
		t.Fatal(err)
	}
	const header = "3 0 "
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Metadata 7 0 R /Names << /EmbeddedFiles << /Names [" + str(1, "a.txt") + " 8 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"",
		stream(4, "page", "", "BT /F1 12 Tf 72 700 Td ("+layoutPageText+") Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		stream(6, "file", "/Type /EmbeddedFile", layoutFileText),
		stream(7, "xmp", "/Type /Metadata /Subtype /XML", layoutXMP),
		"<< /Type /Filespec /F " + str(8, "a.txt") + " /UF " + str(8, "a.txt") + " /EF << /F 6 0 R >> >>",
		"",
		stream(10, "objects", fmt.Sprintf("/Type /ObjStm /N 1 /First %d", len(header)), header+page),
		encrypt.String(),
	}
	objs[8] = strconv.Itoa(lengthHeld)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	var table bytes.Buffer
	entry := func(kind byte, second uint32, third byte) {
		table.WriteByte(kind)
		_ = binary.Write(&table, binary.BigEndian, second)
		table.WriteByte(third)
	}
	entry(0, 0, 0)
	for i, o := range objs {
		if o == "" {
			entry(2, 10, 0)
			continue
		}
		entry(1, uint32(buf.Len()), 0)
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	entry(1, uint32(xref), 0)
	fmt.Fprintf(&buf, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 4 1] /Root 1 0 R /Encrypt %d 0 R /ID [<%x> <%x>] /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		len(objs)+1, len(objs)+2, len(objs), id, id, table.Len(), table.String(), xref)
	return buf.Bytes()
}

// layoutView is what a reader reads of the document: the page's text, the
// attachment and the XMP packet, or the error it met.
type layoutView struct{ page, file, xmp string }

// readLayout reads a document [encryptedLayout.build] wrote, or a copy of it.
func readLayout(data []byte) (v layoutView) {
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return layoutView{page: "open: " + err.Error()}
	}
	defer r.Close()
	read := func(open func(context.Context) (io.ReadCloser, error)) string {
		rc, err := open(ctx)
		if err != nil {
			return "error: " + err.Error()
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			return "error: " + err.Error()
		}
		return string(b)
	}
	if v.page, err = r.ExtractText(ctx, 1); err != nil {
		v.page = "error: " + err.Error()
	}
	v.page = strings.TrimSpace(v.page)
	files, err := r.EmbeddedFiles(ctx)
	switch {
	case err != nil:
		v.file = "error: " + err.Error()
	case len(files) == 1:
		v.file = read(files[0].Open)
	}
	open, err := r.XMPMetadata(ctx)
	switch {
	case err != nil:
		v.xmp = "error: " + err.Error()
	case open != nil:
		v.xmp = read(open)
	}
	return v
}

// TestEncrypt_AESStreamEndsAtItsLastBlock pins that an AES stream decrypts
// whatever its /Length says. ISO 32000-1, 7.3.8.1 keeps the end-of-line marker
// before endstream out of the data, but a stream whose /Length is wrong,
// missing or a reference is measured up to the keyword, and a /Length may count
// the marker. AES data is whole blocks (7.6.2), so those bytes are no part of
// it: left there, they made litho hand the ciphertext on as if it were the
// content, and write it so in a file no longer encrypted.
//
// Data that itself ends in CR or LF keeps every byte, a /Length that stops
// before those bytes included.
//
// # Corpus evidence
//
//   - pdfjs bug1782186.pdf (password Hello): its page is one vector drawing,
//     whose /Length is a right reference. It drew nothing.
func TestEncrypt_AESStreamEndsAtItsLastBlock(t *testing.T) {
	t.Parallel()

	want := layoutView{page: layoutPageText, file: layoutFileText, xmp: layoutXMP}
	off := func(by int) func(int) string {
		return func(n int) string { return strconv.Itoa(n + by) }
	}
	ref := func(int) string { return "9 0 R" }
	lengths := []struct {
		name     string
		length   func(int) string
		indirect func(int) int
	}{
		{name: "right", length: off(0)},
		{name: "too short", length: off(-17)},
		{name: "one byte too short", length: off(-1)},
		{name: "two bytes too short", length: off(-2)},
		{name: "one byte too long", length: off(1)},
		{name: "two bytes too long", length: off(2)},
		{name: "past the file", length: off(1 << 30)},
		{name: "zero", length: func(int) string { return "0" }},
		{name: "missing", length: func(int) string { return "" }},
		{name: "a right reference", length: ref, indirect: func(n int) int { return n }},
		{name: "a wrong reference", length: ref, indirect: func(n int) int { return n - 17 }},
	}
	for algName, alg := range map[string]models.EncryptAlgorithm{"AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256} {
		for _, l := range lengths {
			t.Run(algName+"/"+l.name, func(t *testing.T) {
				t.Parallel()
				for _, marker := range []string{"\n", "\r\n", "\r", ""} {
					for _, tail := range []string{"", "\n", "\r", "\r\n"} {
						for _, stream := range []string{"page", "objects", "file", "xmp"} {
							// One ciphertext in 65,536 ends so.
							if tail == "\r\n" && (l.name != "two bytes too short" || alg != models.EncryptAES128 || marker != "\n" || stream != "page") {
								continue
							}
							data := encryptedLayout{alg: alg, stream: stream, length: l.length, indirect: l.indirect, marker: marker, tail: tail}.build(t)
							if got := readLayout(data); got != want {
								t.Errorf("%s stream, marker %q, data ending in %q: read %+v, want %+v", stream, marker, tail, got, want)
							}
							r := openColorPDF(t, data)
							var out bytes.Buffer
							if err := NewWriter(r).WriteTo(context.Background(), &out, WithFullRewrite(), WithEncryptionRemoval()); err != nil {
								t.Fatalf("WriteTo: %v", err)
							}
							if got := readLayout(out.Bytes()); got != want {
								t.Errorf("%s stream, marker %q, data ending in %q: the decrypted copy reads %+v, want %+v", stream, marker, tail, got, want)
							}
						}
					}
				}
			})
		}
	}
}

// TestEncrypt_AESStreamReadsWhateverItsPadding pins that the end-of-line
// marker does not decide whether a stream is read. litho reads AES data whose
// padding breaks ISO 32000-1, 7.6.2 when /Length is right, and reads it the
// same when the marker was counted.
func TestEncrypt_AESStreamReadsWhateverItsPadding(t *testing.T) {
	t.Parallel()

	right := func(n int) string { return strconv.Itoa(n) }
	missing := func(int) string { return "" }
	for name, pad := range map[string]func(n int) string{
		"other bytes then the length": func(n int) string { return strings.Repeat(" ", n-1) + string(rune(n)) },
		"zeros then the length":       func(n int) string { return strings.Repeat("\x00", n-1) + string(rune(n)) },
		"zeros":                       func(n int) string { return strings.Repeat("\x00", n) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, stream := range []string{"page", "objects", "file"} {
				l := encryptedLayout{alg: models.EncryptAES128, stream: stream, length: right, marker: "\n", pad: pad}
				want := readLayout(l.build(t))
				if want.page != layoutPageText || !strings.HasPrefix(want.file, layoutFileText) {
					t.Fatalf("%s stream, a right /Length: read %+v", stream, want)
				}
				l.length = missing
				if got := readLayout(l.build(t)); got != want {
					t.Errorf("%s stream, no /Length: read %+v, want %+v", stream, got, want)
				}
			}
		})
	}
}
