package crypto

import (
	"bytes"
	"crypto/aes"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/models"
)

// xmpFixture is the opening of a real XMP packet, the shape a producer stores in
// plaintext inside an encrypted file.
const xmpFixture = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/>`

// TestAESDecryptPassesThroughWhatCannotBeCiphertext pins the leniency [aesDecrypt]
// documents: bytes that ISO 32000-1, 7.6.2 could never have produced come back
// exactly as stored, with no error.
//
// # Corpus evidence
//
//   - pdfjs bug1826783.pdf: the file that needs it. It declares
//     /EncryptMetadata true with AESV2 and then stores its /Metadata packet as
//     plaintext, 1544 bytes, which leaves 8 bytes past the initialisation
//     vector.
func TestAESDecryptPassesThroughWhatCannotBeCiphertext(t *testing.T) {
	t.Parallel()

	key := make([]byte, 16)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			name: "a partial block after the IV",
			data: append(make([]byte, aes.BlockSize), xmpFixture...),
		},
		{
			name: "fewer bytes than one block",
			data: []byte("<?xpacket"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := bytes.Clone(tc.data)
			got, err := aesDecrypt(key, tc.data)
			if err != nil {
				t.Fatalf("aesDecrypt returned an error for bytes that are not ciphertext: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("aesDecrypt rewrote the stored bytes:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// TestAESDecryptRoundTripsRealCiphertext is the control: bytes the algorithm did
// produce are decrypted, so the passthrough above cannot be masking a decryption
// that simply never runs.
func TestAESDecryptRoundTripsRealCiphertext(t *testing.T) {
	t.Parallel()

	key := []byte("0123456789abcdef")
	plaintext := []byte(xmpFixture)

	encrypted, err := aesEncrypt(key, plaintext)
	if err != nil {
		t.Fatalf("aesEncrypt: %v", err)
	}
	if (len(encrypted)-aes.BlockSize)%aes.BlockSize != 0 {
		t.Fatalf("fixture is not aligned: %d bytes past the IV", len(encrypted)-aes.BlockSize)
	}

	got, err := aesDecrypt(key, encrypted)
	if err != nil {
		t.Fatalf("aesDecrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Errorf("round trip = %q, want %q", got, plaintext)
	}
}

// aesHandlers returns an authenticated handler for each AES method.
func aesHandlers(t *testing.T) map[string]*Encryptor {
	t.Helper()
	handlers := map[string]*Encryptor{}
	for name, alg := range map[string]models.EncryptAlgorithm{"AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256} {
		enc, _, err := NewEncryptor(models.EncryptConfig{OwnerPassword: "o", Algorithm: alg, Permissions: -1}, []byte("0123456789abcdef"))
		if err != nil {
			t.Fatalf("NewEncryptor: %v", err)
		}
		handlers[name] = enc
	}
	return handlers
}

// TestStreamDecryptDropsTheEndOfLine pins that an AES stream reads the same
// with an end-of-line marker after it as without (ISO 32000-1, 7.3.8.1),
// however its last block is padded, and that a ciphertext that itself ends in
// the bytes of a marker loses none of them.
func TestStreamDecryptDropsTheEndOfLine(t *testing.T) {
	t.Parallel()

	const text = "BT (whole blocks) Tj ET"
	pad := aes.BlockSize - len(text)%aes.BlockSize
	markers := []string{"\n", "\r", "\r\n", "\n\n"}
	for name, enc := range aesHandlers(t) {
		encrypt := enc.StreamEncryptFunc(7, 0, ast.PdfDict{})
		read := func(t *testing.T, dict ast.PdfDict, stored string) string {
			t.Helper()
			got, err := enc.handler.StreamDecryptFunc(7, 0, dict)([]byte(stored))
			if err != nil {
				t.Fatalf("StreamDecryptFunc: %v", err)
			}
			return string(got)
		}
		// blocks returns the initialization vector and the ciphertext of
		// data, whole blocks, without the block of padding encrypt adds. It
		// ends in end.
		blocks := func(t *testing.T, data, end string) string {
			t.Helper()
			for {
				b, err := encrypt([]byte(data))
				if err != nil {
					t.Fatalf("encrypting: %v", err)
				}
				if b = b[:len(b)-aes.BlockSize]; strings.HasSuffix(string(b), end) {
					return string(b)
				}
			}
		}

		for padding, last := range map[string]string{
			"PKCS#7":                      strings.Repeat(string(rune(pad)), pad),
			"other bytes then the length": strings.Repeat("x", pad-1) + string(rune(pad)),
			"zeros then the length":       strings.Repeat("\x00", pad-1) + string(rune(pad)),
			"zeros":                       strings.Repeat("\x00", pad),
		} {
			t.Run(name+"/"+padding, func(t *testing.T) {
				t.Parallel()
				for _, end := range []string{"", "\n", "\r"} {
					stored := blocks(t, text+last, end)
					want := read(t, nil, stored)
					if strings.TrimRight(want, "\x00") != text {
						t.Fatalf("without a marker: read %q, want %q", want, text)
					}
					for _, marker := range markers {
						if got := read(t, nil, stored+marker); got != want {
							t.Errorf("ciphertext ending in %q, then %q: read %q, want %q", end, marker, got, want)
						}
					}
					if got := read(t, nil, stored+" \n"); got != stored+" \n" {
						t.Errorf("ciphertext ending in %q, then a space: read %q, want it as stored", end, got)
					}
				}
			})
		}

		t.Run(name+"/no data", func(t *testing.T) {
			t.Parallel()
			iv := blocks(t, strings.Repeat("x", aes.BlockSize), "")[:aes.BlockSize]
			for _, stored := range []string{"", iv} {
				for _, marker := range append(markers, "") {
					if got := read(t, nil, stored+marker); got != "" {
						t.Errorf("%d bytes, then %q: read %q, want no data", len(stored), marker, got)
					}
				}
			}
		})

		t.Run(name+"/metadata", func(t *testing.T) {
			t.Parallel()
			dict := ast.PdfDict{"Type": ast.PdfName("Metadata")}
			b, err := encrypt([]byte(xmpFixture))
			if err != nil {
				t.Fatalf("encrypting: %v", err)
			}
			clear := strings.Repeat("<?xpacket end=1>", 4)
			for _, marker := range markers {
				if got := read(t, dict, string(b)+marker); got != xmpFixture {
					t.Errorf("enciphered, then %q: read %q, want %q", marker, got, xmpFixture)
				}
				if got := read(t, dict, clear+marker); got != clear+marker {
					t.Errorf("in the clear, then %q: read %q, want it as stored", marker, got)
				}
			}
		})
	}
}

// TestStringDecryptCutsNothing pins that a string, whose length the file
// states exactly, comes back as stored when it is no ciphertext, an end of
// line after whole blocks included.
func TestStringDecryptCutsNothing(t *testing.T) {
	t.Parallel()

	for name, enc := range aesHandlers(t) {
		stored := strings.Repeat("stored in clear ", 3) + "\n"
		got, err := enc.handler.DecryptFunc(7, 0)([]byte(stored))
		if err != nil || string(got) != stored {
			t.Errorf("%s: read %q, %v, want %q", name, got, err, stored)
		}
	}
}
