package email

import (
	"bytes"
	"context"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// The kinds of encryption a message has.
const (
	encryptionSMIME = "S/MIME"
	encryptionPGP   = "OpenPGP"
)

// typePGPVersion is the first part of a message encrypted with PGP/MIME (RFC
// 3156, 4), which some servers leave beside the encrypted one in a message of
// another type.
const typePGPVersion = "application/pgp-encrypted"

// The CMS content types that are encrypted: enveloped, encrypted and
// authenticated-enveloped data (RFC 5652, 6.1 and 8; RFC 5083, 2.1).
var encryptedTypes = []asn1.ObjectIdentifier{
	{1, 2, 840, 113549, 1, 7, 3},
	{1, 2, 840, 113549, 1, 7, 6},
	{1, 2, 840, 113549, 1, 9, 16, 1, 23},
}

// encryptedError reports a message whose content is encrypted. It wraps
// [office.ErrEncrypted].
type encryptedError struct {
	// kind names the encryption.
	kind string
	// subject is the message's, and files what it holds: the encrypted
	// content, first, and the files beside it.
	subject string
	files   []Attachment
}

func (e *encryptedError) Error() string {
	return fmt.Sprintf("%v: the message is encrypted with %s", office.ErrEncrypted, e.kind)
}

func (e *encryptedError) Unwrap() error { return office.ErrEncrypted }

// asEncrypted returns err as an [encryptedError], nil for another error.
func asEncrypted(err error) *encryptedError {
	var e *encryptedError
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// checkEncrypted returns an [encryptedError] when all m has to show is
// encrypted. An encrypted file beside a content that reads is a file.
func (m *Message) checkEncrypted() error {
	if len(m.Body) == 0 {
		if len(m.Attachments) == 0 || slices.ContainsFunc(m.Attachments, func(a Attachment) bool { return a.Encrypted == "" }) {
			return nil
		}
		return &encryptedError{kind: m.Attachments[0].Encrypted, subject: m.Subject, files: m.Attachments}
	}
	var armor strings.Builder
	for _, s := range m.Body {
		text, ok := armored(s)
		if !ok {
			return nil
		}
		armor.WriteString(text + "\n")
	}
	text := []byte(armor.String())
	return &encryptedError{kind: encryptionPGP, subject: m.Subject, files: append([]Attachment{{
		Name: "encrypted.asc", Size: int64(len(text)), Encrypted: encryptionPGP,
		content: func(context.Context) (io.Reader, error) { return bytes.NewReader(text), nil },
	}}, m.Attachments...)}
}

// encryptedItem adds what e holds, the content of an encrypted message
// another item holds, to the files of the message, the first under the name of
// the message: such an item is no file that could be attached as it is.
func (w *walker) encryptedItem(e *encryptedError, name string) {
	if e.subject != "" {
		// A subject is no path: its slashes stay.
		name = strings.NewReplacer("/", "-", `\`, "-").Replace(e.subject)
	}
	for i, a := range e.files {
		if i == 0 && name != "" {
			a.Name = fileName(name+path.Ext(a.Name), a.MIMEType, len(w.m.Attachments)+1)
		}
		w.m.Attachments = append(w.m.Attachments, a)
	}
}

const (
	armorStart = "-----BEGIN PGP MESSAGE-----"
	armorEnd   = "-----END PGP MESSAGE-----"
)

// armored returns the text of a section that holds nothing beside messages
// encrypted with OpenPGP in their text form (RFC 9580, 6.2), false for another.
func armored(s Section) (string, bool) {
	text := s.Text
	if s.HTML != "" {
		if !strings.Contains(s.HTML, armorStart) {
			return "", false
		}
		text = htmlText(s.HTML)
	}
	text = strings.TrimSpace(text)
	for rest := text; rest != ""; rest = strings.TrimSpace(rest) {
		after, ok := strings.CutPrefix(rest, armorStart)
		if !ok {
			return "", false
		}
		if _, rest, ok = strings.Cut(after, armorEnd); !ok {
			return "", false
		}
	}
	return text, text != ""
}

// htmlText returns the text of the HTML document src that a reader sees.
func htmlText(src string) string {
	var b bytes.Buffer
	z := dom.NewTokenizer(strings.NewReader(src))
	skip := atom.Atom(0)
	for {
		switch z.Next() {
		case dom.ErrorToken:
			return b.String()
		case dom.TextToken:
			if skip == 0 {
				b.Write(bytes.ReplaceAll(z.Text(), []byte("\u00A0"), []byte(" ")))
			}
		case dom.StartTagToken:
			name, _ := z.TagName()
			if a := atom.Lookup(name); a == atom.Style || a == atom.Script || a == atom.Title {
				skip = a
			}
		case dom.EndTagToken:
			if name, _ := z.TagName(); atom.Lookup(name) == skip {
				skip = 0
			}
		case dom.SelfClosingTagToken, dom.CommentToken, dom.DoctypeToken:
		}
	}
}
