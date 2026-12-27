package odt

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/officetest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

func TestConvert_Encrypted(t *testing.T) {
	plain := doc{
		body:     `<text:p>Secret memo</text:p><text:p><draw:frame text:anchor-type="as-char" svg:width="2cm" svg:height="1cm"><draw:image xlink:href="Pictures/a.png"/></draw:frame></text:p>`,
		meta:     `<dc:title>Locked</dc:title>`,
		pictures: map[string][]byte{"Pictures/a.png": tinyPNG(t)},
	}.pack(t)
	for _, tc := range []struct {
		name string
		o    officetest.ODFOptions
	}{
		{"aes256-cbc sha256 start key", officetest.ODFOptions{}},
		{"aes256-cbc sha1 start key", officetest.ODFOptions{SHA1Start: true}},
		{"whole package", officetest.ODFOptions{Whole: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := officetest.EncryptODF(t, plain, "s3cret", tc.o)
			d := convertDoc(t, data, office.Options{Password: "s3cret"})
			if got := docText(d); got != "Secret memo" {
				t.Errorf("text = %q", got)
			}
			if d.Metadata.Title != "Locked" {
				t.Errorf("title = %q", d.Metadata.Title)
			}
			for _, w := range d.Warnings {
				if strings.Contains(w.Message, "a.png") {
					t.Errorf("the encrypted picture did not load: %v", w)
				}
			}
			for _, pw := range []string{"", "wrong"} {
				_, err := Convert(context.Background(), bytes.NewReader(data), fixtureFonts(t), office.Options{Password: pw})
				if !errors.Is(err, office.ErrEncrypted) {
					t.Errorf("password %q: err = %v, want office.ErrEncrypted", pw, err)
				}
			}
		})
	}
}

func TestConvert_FlatIgnoresPassword(t *testing.T) {
	d := doc{body: `<text:p>Flat text</text:p>`}
	flat := `<?xml version="1.0" encoding="UTF-8"?><office:document ` + nsDecl + ` office:mimetype="application/vnd.oasis.opendocument.text">` +
		testPageLayout + `<office:body><office:text>` + d.body + `</office:text></office:body></office:document>`
	for _, pw := range []string{"", "anything"} {
		got := convertDoc(t, []byte(flat), office.Options{Password: pw})
		if txt := docText(got); txt != "Flat text" {
			t.Errorf("password %q: text = %q", pw, txt)
		}
	}
}

// TestConvert_LibreOfficeEncrypted opens the memo the pinned image's
// LibreOffice encrypted with the password "foo" in its three schemes
// (pkg/internal/offcrypto/testdata/soffice.sh writes them), skipping when
// they are absent.
func TestConvert_LibreOfficeEncrypted(t *testing.T) {
	for _, name := range []string{"memo-blowfish.odt", "memo-aes-cbc.odt", "memo-gcm.odt"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "offcrypto", "soffice", name))
			if errors.Is(err, os.ErrNotExist) {
				t.Skipf("%s is absent: run pkg/internal/offcrypto/testdata/soffice.sh", name)
			}
			if err != nil {
				t.Fatal(err)
			}
			d := convertDoc(t, data, office.Options{Password: "foo"})
			if got := docText(d); !strings.Contains(got, "This memo records the Q4 decisions.") {
				t.Errorf("text = %q", got)
			}
			if _, err := Convert(context.Background(), bytes.NewReader(data), fixtureFonts(t), office.Options{Password: "bar"}); !errors.Is(err, office.ErrEncrypted) {
				t.Errorf("wrong password: err = %v", err)
			}
		})
	}
}
