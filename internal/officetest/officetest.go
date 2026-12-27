// Package officetest encrypts Office documents for the tests of the
// converters that open them.
package officetest

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1" //nolint:gosec // both formats derive their keys with SHA-1
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/crypto/pbkdf2"

	"github.com/gotenberg/litho/internal/cfbtest"
)

// EncryptOOXML returns the package pkg encrypted with password as the
// Standard encryption of MS-OFFCRYPTO, 2.3.4.5 to 2.3.4.9, writes it with
// AES-128. The salt and the verifier are fixed: the test is deterministic.
func EncryptOOXML(t testing.TB, pkg []byte, password string) []byte {
	t.Helper()
	le := binary.LittleEndian
	utf16le := func(s string) []byte {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			out = le.AppendUint16(out, u)
		}
		return out
	}
	const aes128, sha1ID, rsaAES, flags = 0x660e, 0x8004, 0x18, 0x24
	salt, verifier := bytes.Repeat([]byte{7}, 16), []byte("sixteen bytes...")
	h := sha1.Sum(append(bytes.Clone(salt), utf16le(password)...)) //nolint:gosec // MS-OFFCRYPTO 2.3.4.7 fixes SHA-1
	for i := range uint32(50000) {
		h = sha1.Sum(append(le.AppendUint32(nil, i), h[:]...)) //nolint:gosec // as above
	}
	h = sha1.Sum(le.AppendUint32(h[:], 0)) //nolint:gosec // as above
	pad := bytes.Repeat([]byte{0x36}, 64)
	for i, b := range h {
		pad[i] ^= b
	}
	key := sha1.Sum(pad) //nolint:gosec // as above
	block, err := aes.NewCipher(key[:16])
	if err != nil {
		t.Fatal(err)
	}
	ecb := func(p []byte) []byte {
		p = append(bytes.Clone(p), make([]byte, (16-len(p)%16)%16)...)
		for i := 0; i < len(p); i += 16 {
			block.Encrypt(p[i:], p[i:])
		}
		return p
	}
	var header []byte
	for _, v := range []uint32{flags, 0, aes128, sha1ID, 128, rsaAES, 0, 0} {
		header = le.AppendUint32(header, v)
	}
	header = append(header, utf16le("Microsoft Enhanced RSA and AES Cryptographic Provider\x00")...)
	info := []byte{4, 0, 2, 0}
	info = le.AppendUint32(info, flags)
	info = le.AppendUint32(info, uint32(len(header))) //nolint:gosec // about a hundred bytes
	info = append(info, header...)
	info = le.AppendUint32(info, 16)
	info = append(append(info, salt...), ecb(verifier)...)
	info = le.AppendUint32(info, sha1.Size)
	hash := sha1.Sum(verifier) //nolint:gosec // MS-OFFCRYPTO 2.3.4.9 fixes SHA-1
	info = append(info, ecb(hash[:])...)
	return cfbtest.Build(t, 3, []cfbtest.Entry{
		{Name: "EncryptionInfo", Data: info},
		{Name: "EncryptedPackage", Data: append(le.AppendUint64(nil, uint64(len(pkg))), ecb(pkg)...)},
	})
}

// ODFOptions selects how [EncryptODF] encrypts.
type ODFOptions struct {
	SHA1Start bool // the start key is SHA-1 of the password, else SHA-256
	Whole     bool // LibreOffice's whole-package encryption (encrypted-package)
}

// EncryptODF returns the package pkg with every entry but the mimetype and
// the manifest encrypted with password as ODF 1.3 Part 2, 3.4 says: the
// entry deflated, AES-256-CBC with a key PBKDF2-HMAC-SHA1 derives from the
// password's SHA-256 (or SHA-1) start key, padded as xmlenc-core 5.2, and
// the SHA-256 of its first 1024 deflated bytes as the checksum. The salts
// and IVs come from a fixed counter: the test is deterministic.
func EncryptODF(t testing.TB, pkg []byte, password string, o ODFOptions) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		name string
		data []byte
	}
	entries := make([]entry, 0, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry{f.Name, b})
	}
	mime := ""
	for _, e := range entries {
		if e.name == "mimetype" {
			mime = string(e.data)
		}
	}
	seed := byte(1)
	next := func(n int) []byte {
		out := make([]byte, n)
		for i := range out {
			out[i] = seed
			seed++
		}
		return out
	}
	b64 := base64.StdEncoding.EncodeToString
	encrypt := func(plain []byte) ([]byte, string) {
		var z bytes.Buffer
		// NewWriter fails only for a level out of range.
		w, _ := flate.NewWriter(&z, flate.BestCompression)
		if _, err := w.Write(plain); err != nil {
			t.Fatal(err)
		}
		w.Close()
		deflated := z.Bytes()
		var start []byte
		startName := "http://www.w3.org/2000/09/xmldsig#sha256"
		if o.SHA1Start {
			s := sha1.Sum([]byte(password)) //nolint:gosec // the start key ODF 1.3 Part 2, 4.16.6 names
			start, startName = s[:], "http://www.w3.org/2000/09/xmldsig#sha1"
		} else {
			s := sha256.Sum256([]byte(password))
			start = s[:]
		}
		salt, iv := next(16), next(16)
		key := pbkdf2.Key(start, salt, 1024, 32, sha1.New)
		sum := sha256.Sum256(deflated[:min(len(deflated), 1024)])
		n := 16 - len(deflated)%16
		padded := append(bytes.Clone(deflated), bytes.Repeat([]byte{byte(n)}, n)...)
		block, _ := aes.NewCipher(key)
		out := make([]byte, len(padded))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
		data := fmt.Sprintf(`<manifest:encryption-data manifest:checksum-type="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0#sha256-1k" manifest:checksum="%s">`+
			`<manifest:algorithm manifest:algorithm-name="http://www.w3.org/2001/04/xmlenc#aes256-cbc" manifest:initialisation-vector="%s"/>`+
			`<manifest:start-key-generation manifest:start-key-generation-name="%s" manifest:key-size="%d"/>`+
			`<manifest:key-derivation manifest:key-derivation-name="PBKDF2" manifest:key-size="32" manifest:iteration-count="1024" manifest:salt="%s"/>`+
			`</manifest:encryption-data>`, b64(sum[:]), b64(iv), startName, len(start), b64(salt))
		return out, data
	}
	const mani = `<?xml version="1.0" encoding="UTF-8"?><manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">`
	write := func(files []entry, stored map[string]bool) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range files {
			m := zip.Deflate
			if stored[e.name] {
				m = zip.Store
			}
			w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: m})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	if o.Whole {
		inner := write(entries, map[string]bool{"mimetype": true})
		enc, data := encrypt(inner)
		m := mani + `<manifest:file-entry manifest:full-path="/" manifest:media-type="` + mime + `"/>` +
			fmt.Sprintf(`<manifest:file-entry manifest:full-path="encrypted-package" manifest:media-type="" manifest:size="%d">`, len(inner)) + data +
			`</manifest:file-entry></manifest:manifest>`
		return write([]entry{{"mimetype", []byte(mime)}, {"META-INF/manifest.xml", []byte(m)}, {"encrypted-package", enc}},
			map[string]bool{"mimetype": true, "encrypted-package": true})
	}
	var sb strings.Builder
	sb.WriteString(mani + `<manifest:file-entry manifest:full-path="/" manifest:media-type="` + mime + `"/>`)
	stored := map[string]bool{"mimetype": true}
	var out []entry
	for _, e := range entries {
		switch e.name {
		case "mimetype":
			out = append(out, e)
		case "META-INF/manifest.xml":
		default:
			enc, data := encrypt(e.data)
			fmt.Fprintf(&sb, `<manifest:file-entry manifest:full-path="%s" manifest:media-type="text/xml" manifest:size="%d">%s</manifest:file-entry>`, e.name, len(e.data), data)
			out = append(out, entry{e.name, enc})
			stored[e.name] = true
		}
	}
	sb.WriteString(`</manifest:manifest>`)
	out = append(out, entry{"META-INF/manifest.xml", []byte(sb.String())})
	return write(out, stored)
}
