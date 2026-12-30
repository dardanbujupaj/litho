package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// undecryptable returns the layout of a document whose stream holds bytes that
// are not whole AES blocks: its /Length is wrong, and more than an end-of-line
// marker stands between its data and the endstream keyword.
func undecryptable(alg models.EncryptAlgorithm, stream string) encryptedLayout {
	return encryptedLayout{
		alg:    alg,
		stream: stream,
		length: func(n int) string { return strconv.Itoa(n - 17) },
		marker: "junk\n",
	}
}

// layoutStreams are the streams [encryptedLayout.build] writes, and their
// object numbers.
var layoutStreams = map[string]int{"page": 4, "objects": 10, "file": 6, "xmp": 7}

// TestEncrypt_UndecryptableStreamFailsTheCopy pins that an operation that hands
// a document's content on fails on a stream the key does not decrypt, with an
// error that names the object, instead of writing the stream's encrypted bytes
// as its content, or a document without the page the stream holds. An
// operation that does not take the stream succeeds.
func TestEncrypt_UndecryptableStreamFailsTheCopy(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	write := func(r *Reader, opts ...WriteOption) error {
		return NewWriter(r).WriteTo(ctx, io.Discard, append(opts, WithFullRewrite())...)
	}
	run := func(p *Pipeline) error {
		_, err := p.WriteTo(ctx, io.Discard, WithEncryptionRemoval())
		return err
	}
	clear := WithEncryptionRemoval()
	// leaves lists the streams an operation does not take: the XMP packet
	// describes a whole document, and a page alone has no attachment.
	for name, op := range map[string]struct {
		run    func(r, sound *Reader) error
		leaves string
	}{
		"decrypt":         {run: func(r, _ *Reader) error { return write(r, clear) }},
		"keep encryption": {run: func(r, _ *Reader) error { return write(r) }},
		"encrypt anew": {run: func(r, _ *Reader) error {
			return write(r, WithEncryption(models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES256}))
		}},
		"optimize": {run: func(r, _ *Reader) error {
			return write(r, clear, WithObjectStreams(), WithDedup(), WithFontSubsetting(), WithStreamCompression(), WithImageRecompression())
		}},
		"rotate": {run: func(r, _ *Reader) error {
			w := NewWriter(r)
			return errors.Join(w.RotatePages(90, 1), w.WriteTo(ctx, io.Discard, clear))
		}},
		"merge first":  {run: func(r, sound *Reader) error { return Merge(ctx, []*Reader{r, sound}, io.Discard, clear) }},
		"merge second": {run: func(r, sound *Reader) error { return Merge(ctx, []*Reader{sound, r}, io.Discard, clear) }, leaves: "xmp"},
		"split":        {run: func(r, _ *Reader) error { return Split(ctx, r, []int{1}, io.Discard, clear) }},
		"insert": {run: func(r, sound *Reader) error {
			w := NewWriter(sound)
			return errors.Join(w.InsertPages(1, r), w.WriteTo(ctx, io.Discard, clear))
		}, leaves: "xmp file"},
		"compose": {run: func(r, _ *Reader) error {
			return Compose(ctx, 612, 792, []Placement{{Source: r}}, io.Discard, clear)
		}, leaves: "xmp file"},
		"PDF/A": {run: func(r, _ *Reader) error {
			_, err := NewWriter(r).RemediatePDFA(ctx, models.PDFA3b)
			return err
		}, leaves: "xmp"},
		"PDF/UA": {run: func(r, _ *Reader) error {
			_, err := NewWriter(r).RemediatePDFUA(ctx, models.PDFUA1)
			return err
		}},
		"split stage": {run: func(r, _ *Reader) error { return run(NewPipeline().Open(r).Split([]int{1})) }},
		"merge stage": {run: func(r, sound *Reader) error {
			return run(NewPipeline().Open(sound).Merge([]*Reader{r}))
		}, leaves: "xmp"},
		"PDF/A stage": {run: func(r, _ *Reader) error {
			return run(NewPipeline().Open(r).Apply(func(ctx context.Context, w *Writer) error {
				_, err := w.RemediatePDFA(ctx, models.PDFA3b)
				return err
			}))
		}, leaves: "xmp"},
		"merged pipelines": {run: func(r, sound *Reader) error {
			return run(NewPipeline().MergePipelines([]*Pipeline{NewPipeline().Open(sound), NewPipeline().Open(r)}))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, alg := range []models.EncryptAlgorithm{models.EncryptAES128, models.EncryptAES256} {
				sound := encryptedLayout{alg: alg}.build(t)
				if err := op.run(openColorPDF(t, sound), openColorPDF(t, sound)); err != nil {
					t.Fatalf("%v, a sound document: %v", alg, err)
				}
				for stream, num := range layoutStreams {
					err := op.run(openColorPDF(t, undecryptable(alg, stream).build(t)), openColorPDF(t, sound))
					if strings.Contains(op.leaves, stream) {
						if err != nil {
							t.Errorf("%v, the %s stream, which it does not take: %v", alg, stream, err)
						}
						continue
					}
					want := fmt.Sprintf("the stream of object %d cannot be decrypted: ", num)
					if !errors.Is(err, ErrMalformedPDF) || !IsInvalidInput(err) || !strings.Contains(err.Error(), want) {
						t.Errorf("%v, the %s stream: got %v, want an ErrMalformedPDF saying %q", alg, stream, err, want)
					}
				}
			}
		})
	}
}

// TestEncrypt_UndecryptableStreamLeavesTheRestReadable pins that text,
// rendering, validation and the other attachments give what the rest of the
// document holds, as they do for a stream damaged otherwise.
func TestEncrypt_UndecryptableStreamLeavesTheRestReadable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	sound := layoutView{page: layoutPageText, file: layoutFileText, xmp: layoutXMP}
	for stream, num := range layoutStreams {
		data := undecryptable(models.EncryptAES128, stream).build(t)
		got := readLayout(data)
		says := fmt.Sprintf("the stream of object %d cannot be decrypted", num)
		want := sound
		switch stream {
		case "page":
			want.page = ""
		case "objects":
			// The page is in the stream, and any page may hold an attachment.
			want.page, want.file = got.page, got.file
			if !strings.Contains(got.file, says) {
				t.Errorf("the attachments read %q, want an error saying %q", got.file, says)
			}
		case "file":
			want.file = got.file
			if !strings.Contains(got.file, says) {
				t.Errorf("the attachment reads %q, want an error saying %q", got.file, says)
			}
		case "xmp":
			want.xmp = got.xmp
			if !strings.Contains(got.xmp, says) {
				t.Errorf("the XMP packet reads %q, want an error saying %q", got.xmp, says)
			}
		}
		if got != want {
			t.Errorf("%s stream: read %+v, want %+v", stream, got, want)
		}
		r := openColorPDF(t, data)
		if _, err := r.ValidatePDFAReport(ctx, models.PDFA2b); err != nil {
			t.Errorf("%s stream: ValidatePDFAReport: %v", stream, err)
		}
		if stream == "objects" {
			continue
		}
		if err := r.RenderPage(ctx, 1, func(image.Image) error { return nil }); err != nil {
			t.Errorf("%s stream: RenderPage: %v", stream, err)
		}
	}
}

// TestEncrypt_StreamLengthReference pins that a /Length written as a reference
// takes nothing away from an enciphered stream, wherever it leads and however
// short it is.
func TestEncrypt_StreamLengthReference(t *testing.T) {
	t.Parallel()

	want := layoutView{page: layoutPageText, file: layoutFileText, xmp: layoutXMP}
	for _, stream := range []string{"page", "objects", "file", "xmp"} {
		for name, ref := range map[string]string{
			"its own stream":                   fmt.Sprintf("%d 0 R", layoutStreams[stream]),
			"an object of an object stream":    "3 0 R",
			"an object the file does not hold": "99 0 R",
			"a dictionary":                     "2 0 R",
		} {
			l := encryptedLayout{alg: models.EncryptAES128, stream: stream, length: func(int) string { return ref }, marker: "\n"}
			if got := readLayout(l.build(t)); got != want {
				t.Errorf("%s stream, its length %s: read %+v, want %+v", stream, name, got, want)
			}
		}
		for _, short := range []int{0, 1, 2} {
			l := encryptedLayout{alg: models.EncryptRC4_128, stream: stream, length: func(int) string { return "9 0 R" }, indirect: func(n int) int { return n - short }}
			if got := readLayout(l.build(t)); got != want {
				t.Errorf("RC4, %s stream, a length %d bytes short: read %+v, want %+v", stream, short, got, want)
			}
		}
	}
}

// TestEncrypt_ObjectThatDoesNotResolveIsCopiedAsNull pins that only an object
// stream that cannot be decrypted fails a copy: a reference to an object the
// file does not hold is a reference to null (ISO 32000-1, 7.3.10), and so is
// one to an object that does not parse.
func TestEncrypt_ObjectThatDoesNotResolveIsCopiedAsNull(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := encryptedLayout{alg: models.EncryptAES128}.build(t)
	for name, broken := range map[string][]byte{
		"an undefined object": bytes.Replace(data, []byte("/EF << /F 6 0 R >>"), []byte("/EF << /F 96 0 R>>"), 1),
		"a damaged object":    bytes.Replace(data, []byte("<< /Type /Font /Subtype"), []byte(")) /Type /Font /Subtype"), 1),
	} {
		if bytes.Equal(broken, data) || len(broken) != len(data) {
			t.Fatalf("%s: the fixture does not hold what it replaces", name)
		}
		r := openColorPDF(t, broken)
		var out bytes.Buffer
		if err := NewWriter(r).WriteTo(ctx, &out, WithFullRewrite(), WithEncryptionRemoval()); err != nil {
			t.Errorf("%s: WriteTo: %v", name, err)
		}
		if err := Merge(ctx, []*Reader{r}, &out, WithEncryptionRemoval()); err != nil {
			t.Errorf("%s: Merge: %v", name, err)
		}
	}
}
