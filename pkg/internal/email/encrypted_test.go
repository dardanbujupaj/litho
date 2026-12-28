package email

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// enveloped, envelopedAuth and compressed are CMS messages of a content type
// alone: enveloped, authenticated-enveloped and compressed data.
var (
	enveloped     = string([]byte{0x30, 0x0f, 0x06, 0x09, 0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x07, 0x03, 0xa0, 0x02, 0x30, 0x00})
	envelopedAuth = string([]byte{0x30, 0x11, 0x06, 0x0b, 0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x10, 0x01, 0x17, 0xa0, 0x02, 0x30, 0x00})
	compressed    = string([]byte{0x30, 0x11, 0x06, 0x0b, 0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x10, 0x01, 0x09, 0xa0, 0x02, 0x30, 0x00})
)

const testArmor = "-----BEGIN PGP MESSAGE-----\n\nhQEMA\n=ab12\n-----END PGP MESSAGE-----"

// smimePart is an S/MIME entity of a CMS message.
func smimePart(params, cms string) string {
	return "Content-Type: application/pkcs7-mime; " + params + "\nContent-Transfer-Encoding: base64\n\n" + base64.StdEncoding.EncodeToString([]byte(cms)) + "\n"
}

const pgpMIME = `Content-Type: multipart/encrypted; protocol="application/pgp-encrypted"; boundary=e

--e
Content-Type: application/pgp-encrypted

Version: 1
--e
Content-Type: application/octet-stream

` + testArmor + "\n--e--\n"

// mixed is a multipart/mixed entity of parts.
func mixed(parts ...string) string {
	return "Content-Type: multipart/mixed; boundary=m\n\n--m\n" + strings.Join(parts, "\n--m\n") + "\n--m--\n"
}

func TestReadEML_Encrypted(t *testing.T) {
	for name, tc := range map[string]struct{ src, kind string }{
		"S/MIME":                       {smimePart("smime-type=enveloped-data", enveloped), encryptionSMIME},
		"S/MIME of no stated type":     {smimePart("name=smime.p7m", enveloped), encryptionSMIME},
		"S/MIME, authenticated":        {smimePart("name=smime.p7m", envelopedAuth), encryptionSMIME},
		"S/MIME that does not read":    {smimePart("smime-type=enveloped-data", "x"), encryptionSMIME},
		"S/MIME alone in a mixed":      {mixed(smimePart("name=smime.p7m", enveloped)), encryptionSMIME},
		"PGP/MIME":                     {pgpMIME, encryptionPGP},
		"PGP/MIME a server took apart": {mixed("Content-Type: text/plain\n\n", "Content-Type: application/pgp-encrypted\n\nVersion: 1", "Content-Type: application/octet-stream; name=encrypted.asc\n\nx"), encryptionPGP},
		"PGP text":                     {"\n" + testArmor + "\n", encryptionPGP},
		"two PGP texts":                {"\n" + testArmor + "\n\n" + testArmor + "\n", encryptionPGP},
		"PGP in HTML":                  {"Content-Type: text/html\n\n<title>x</title><style>p{}</style><pre>" + testArmor + "</pre>&nbsp;", encryptionPGP},
		"PGP text and a file":          {mixed("Content-Type: text/plain\n\n"+testArmor, "Content-Type: application/pdf; name=a.pdf.pgp\n\nx"), encryptionPGP},
	} {
		_, _, err := readEML(context.Background(), crlf(testHead+tc.src), Options{})
		if !errors.Is(err, office.ErrEncrypted) || !strings.HasSuffix(err.Error(), "the message is encrypted with "+tc.kind) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestReadEML_NotEncrypted prints what reads of a message that holds
// something encrypted, which stays a file of it.
func TestReadEML_NotEncrypted(t *testing.T) {
	forward := func(src string) string {
		return mixed("Content-Type: text/plain\n\nSee below", "Content-Type: message/rfc822\n\nSubject: Secret/plan\nFrom: ada@example.com\n"+src)
	}
	for name, tc := range map[string]struct{ src, want, marked string }{
		"a quoted PGP text":      {"\nHe wrote:\n" + testArmor + "\n", `text "He wrote:`, ""},
		"a PGP text in a quote":  {"\n> " + strings.ReplaceAll(testArmor, "\n", "\n> "), `text "> -----BEGIN`, ""},
		"a PGP text cut short":   {"\n-----BEGIN PGP MESSAGE-----\n\nhQ\n", `text "-----BEGIN`, ""},
		"a signed PGP text":      {"\n-----BEGIN PGP SIGNED MESSAGE-----\n\nHi\n", `text "-----BEGIN PGP SIGNED`, ""},
		"a forwarded S/MIME one": {forward(smimePart("name=smime.p7m", enveloped)), "file Secret-plan.eml message/rfc822 ", "Secret-plan.eml S/MIME"},
		"a forwarded PGP one":    {forward(pgpMIME), "file Secret-plan.eml message/rfc822 ", "Secret-plan.eml OpenPGP"},
		"a part beside a text":   {mixed(smimePart("name=smime.p7m", enveloped), "Content-Type: text/plain\n\nThe list's footer"), "file smime.p7m application/pkcs7-mime 17", "smime.p7m S/MIME"},
		"compressed data":        {smimePart("name=smime.p7z", compressed), "file smime.p7z application/pkcs7-mime 19", ""},
	} {
		m, _ := readTest(t, testHead+tc.src)
		if got := show(m); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
		if got := markedFiles(m); got != tc.marked {
			t.Errorf("%s: encrypted files %q, want %q", name, got, tc.marked)
		}
	}
}

// markedFiles names the encrypted files of m and their encryption.
func markedFiles(m *Message) string {
	var out []string
	for _, a := range m.Attachments {
		if a.Encrypted != "" {
			out = append(out, a.Name+" "+a.Encrypted)
		}
	}
	return strings.Join(out, ", ")
}

func TestReadMSG_Encrypted(t *testing.T) {
	file := func(n, name, mimeType, data string) cfbtest.Entry {
		return dir(attachmentPrefix+"#0000000"+n, fixed(partHeader), uni(propAttachLongFilename, name), uni(propAttachMIMETag, mimeType), bin(propAttachData, []byte(data)))
	}
	smime := []cfbtest.Entry{uni(propMessageClass, "IPM.Note.SMIME"), uni(propSubject, "Secret"), file("0", "smime.p7m", "", enveloped)}
	pgp := []cfbtest.Entry{uni(propMessageClass, "IPM.Note"), uni(propSubject, "Secret"), file("0", "PGPMIME version identification.dat", "application/pgp-encrypted", "Version: 1"), file("1", "encrypted.asc", "application/octet-stream", testArmor)}
	text := []cfbtest.Entry{uni(propMessageClass, "IPM.Note"), uni(propSubject, "Secret"), uni(propBody, testArmor), file("0", "a.pdf.pgp", "", "x")}
	rich := []cfbtest.Entry{uni(propMessageClass, "IPM.Note"), uni(propSubject, "Secret"), bin(propRTFCompressed, rawRTF(`{\rtf1 `+strings.ReplaceAll(testArmor, "\n", `\par `)+"}")), file("0", "a.pdf.pgp", "", "x")}
	for name, tc := range map[string]struct {
		item       []cfbtest.Entry
		kind, want string
	}{
		"S/MIME":   {smime, encryptionSMIME, "Secret.p7m S/MIME"},
		"PGP/MIME": {pgp, encryptionPGP, "Secret.asc OpenPGP"},
		"PGP text": {text, encryptionPGP, "Secret.asc OpenPGP"},

		"PGP text in rich text": {rich, encryptionPGP, "Secret.asc OpenPGP"},
	} {
		_, _, err := readMSG(context.Background(), cfbtest.Build(t, 3, append([]cfbtest.Entry{fixed(fileHeader)}, tc.item...)), Options{})
		if !errors.Is(err, office.ErrEncrypted) || !strings.HasSuffix(err.Error(), "with "+tc.kind) {
			t.Errorf("%s: %v", name, err)
		}
		// Attached to a message that reads, it leaves its content as a file.
		inner := cfbtest.Entry{Name: valueName(propAttachData, typeObject), Entries: append([]cfbtest.Entry{fixed(innerHeader)}, tc.item...)}
		m, _, err := readMSG(context.Background(), cfbtest.Build(t, 3, []cfbtest.Entry{
			fixed(fileHeader), uni(propMessageClass, "IPM.Note"), uni(propBody, "See below"),
			dir(attachmentPrefix+"#00000000", fixed(partHeader), inner),
		}), Options{})
		if err != nil {
			t.Fatalf("%s, attached: %v", name, err)
		}
		if got := markedFiles(m); got != tc.want || len(m.Body) != 1 {
			t.Errorf("%s, attached: files %q, want %q; %d sections", name, got, tc.want, len(m.Body))
		}
		i := slices.IndexFunc(m.Attachments, func(a Attachment) bool { return a.Encrypted != "" })
		if i < 0 {
			continue
		}
		if data, err := dataOf(m.Attachments[i]); err != nil || len(data) == 0 {
			t.Errorf("%s, attached: data %q, %v", name, data, err)
		}
	}
}
