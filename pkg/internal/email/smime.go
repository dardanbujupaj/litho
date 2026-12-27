package email

import (
	"encoding/asn1"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ber"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The content types of a CMS message (RFC 5652, 5.1, 6.1 and 4).
var (
	oidData       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidSignedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
)

// contentInfo is a CMS message (RFC 5652, 3).
type contentInfo struct {
	Type asn1.ObjectIdentifier
	// Content is the explicit [0] element: its bytes are the content's own.
	Content asn1.RawValue `asn1:"optional"`
}

// signedData is the start of a SignedData value (RFC 5652, 5.1): what
// follows the content is not read.
type signedData struct {
	Version    int
	Algorithms asn1.RawValue
	Content    contentInfo
}

// smime reads p, an S/MIME message (RFC 8551, 3): the content of a signed
// one is the message's, and an encrypted one is attached as it is.
//
// No signature is checked: the page says nothing of one.
func (w *walker) smime(p part, ct mediaType, enc transfer, name string, depth int, shown bool) error {
	if name == "" {
		name = "smime.p7m"
	}
	raw, err := w.open(p.raw, enc)
	if err != nil {
		return err
	}
	var content []byte
	kind := contentType(w.peek(raw, 0, contentTypeBytes))
	if len(kind) == 0 || kind.Equal(oidSignedData) {
		// The message is read whole, and its definite form, as long at most,
		// made of it: the content is a part of that one.
		data, charged, err := w.bytes(raw)
		if err != nil {
			return err
		}
		if err := w.mem.ChargeUnits(int64(len(data)), 1, "a signed message"); err != nil {
			return err
		}
		content, kind = signedContent(data)
		if content == nil {
			charged += int64(len(data))
		}
		w.mem.Release(charged)
	}
	switch {
	case content != nil:
		h, body := w.splitHeader(held(content))
		return w.part(part{h: h, raw: body}, depth+1, shown)
	case strings.EqualFold(ct.params["smime-type"], "certs-only"):
	case slices.ContainsFunc(encryptedTypes, kind.Equal), len(kind) == 0 && isEnveloped(ct.params["smime-type"]):
		w.attach(p, enc, ct.value, name)
		w.m.Attachments[len(w.m.Attachments)-1].Encrypted = encryptionSMIME
		return nil
	case kind.Equal(oidSignedData) || len(kind) == 0:
		w.warn(warn.PartMalformed, warn.Omitted, "a signed content does not read: it is attached as it is")
	default:
		w.warn(warn.ContentUnsupported, warn.Omitted, "an S/MIME content of type %v is not read: it is attached as it is", kind)
	}
	w.attach(p, enc, ct.value, name)
	return nil
}

// contentTypeBytes is how much of a CMS message holds its content type: a tag
// and a length before it, and an object identifier.
const contentTypeBytes = 64

// contentType returns the content type of the CMS message that starts with
// head, nil when it does not show there.
func contentType(head []byte) asn1.ObjectIdentifier {
	if len(head) < 2 || head[0] != 0x30 {
		return nil
	}
	// ITU-T X.690, 8.1.3: the length takes a byte, or as many more as its low
	// bits say.
	at := 2
	if n := int(head[1]); n > 0x80 {
		at += n & 0x7F
	}
	var kind asn1.ObjectIdentifier
	if at >= len(head) {
		return nil
	}
	if _, err := asn1.Unmarshal(head[at:], &kind); err != nil {
		return nil
	}
	return kind
}

// isEnveloped reports a smime-type parameter that states an encrypted content
// (RFC 8551, 3.2.2).
func isEnveloped(smimeType string) bool {
	return strings.EqualFold(smimeType, "enveloped-data") || strings.EqualFold(smimeType, "authEnveloped-data")
}

// signedContent returns the content of a CMS SignedData message, nil for
// another or one that does not hold it, and the message's content type. The
// content is of a copy of data.
func signedContent(data []byte) ([]byte, asn1.ObjectIdentifier) {
	der, _, err := ber.ToDER(data)
	if err != nil {
		return nil, nil
	}
	var info contentInfo
	if _, err := asn1.Unmarshal(der, &info); err != nil || !info.Type.Equal(oidSignedData) {
		return nil, info.Type
	}
	var seq asn1.RawValue
	if _, err := asn1.Unmarshal(info.Content.Bytes, &seq); err != nil {
		return nil, info.Type
	}
	// SignedData goes on after its content with certificates and
	// signatures, which a struct of its first fields would refuse.
	var sd signedData
	rest, err := asn1.Unmarshal(seq.Bytes, &sd.Version)
	if err == nil {
		rest, err = asn1.Unmarshal(rest, &sd.Algorithms)
	}
	if err == nil {
		_, err = asn1.Unmarshal(rest, &sd.Content)
	}
	if err != nil || !sd.Content.Type.Equal(oidData) {
		return nil, info.Type
	}
	var octets asn1.RawValue
	if _, err := asn1.Unmarshal(sd.Content.Content.Bytes, &octets); err != nil || octets.Class != asn1.ClassUniversal || octets.Tag != asn1.TagOctetString || octets.IsCompound {
		return nil, info.Type
	}
	return octets.Bytes, info.Type
}
