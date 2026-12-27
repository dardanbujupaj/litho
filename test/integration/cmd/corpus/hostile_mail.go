package main

import (
	"bytes"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/gotenberg/litho/internal/cfbtest"
)

const (
	// mailNesting is how deep forwarded messages and multiparts nest: past
	// the 32 litho reads.
	mailNesting = 200
	// mailParts passes the 10,000 parts a message may have.
	mailParts = 20_000
	// mailRecipients passes the 5,000 addresses a field may have.
	mailRecipients = 20_000
	// mailHeaderBytes passes the 1 MiB a header may have.
	mailHeaderBytes = 8 << 20
)

// mailHostile returns the hostile emails, the Outlook items last.
func mailHostile() []hostileDoc {
	docs := []hostileDoc{
		{"empty", func(map[string][]byte) ([]byte, error) { return nil, nil }},
		{"not-a-message", func(map[string][]byte) ([]byte, error) {
			return bytes.Repeat([]byte("This text has no header of a message.\r\n"), 64), nil
		}},
		{"truncated", func(map[string][]byte) ([]byte, error) {
			mail := hostileMail("multipart/mixed; boundary=b", mailPart("text/html", "<p>"+hostileMarker+"</p>")+
				mailFile("photo.png", "image/png", pixelPNG())+mailFile("notes.txt", "text/plain", bytes.Repeat([]byte("Notes. "), 200)))
			return mail[:len(mail)-400], nil
		}},
		{"no-boundary", func(map[string][]byte) ([]byte, error) {
			return hostileMail("multipart/mixed", mailPart("text/plain", hostileMarker)), nil
		}},
		{"boundary-reused", func(map[string][]byte) ([]byte, error) {
			return hostileMail("multipart/mixed; boundary=b", mailPart("text/html", "<p>"+hostileMarker+"</p>")+
				strings.Repeat("--b\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n", mailNesting)), nil
		}},
		{"multipart-deep", func(map[string][]byte) ([]byte, error) {
			var b strings.Builder
			b.WriteString(mailPart("text/html", "<p>"+hostileMarker+"</p>"))
			for i := range mailNesting {
				fmt.Fprintf(&b, "--%s\r\nContent-Type: multipart/mixed; boundary=n%d\r\n\r\n", mailBoundary(i-1), i)
			}
			b.WriteString("--" + mailBoundary(mailNesting-1) + "\r\n\r\nThe deepest part\r\n")
			return hostileMail("multipart/mixed; boundary=b", b.String()), nil
		}},
		{"messages-deep", func(map[string][]byte) ([]byte, error) {
			message := "Subject: The deepest message\r\n\r\nThe deepest text\r\n"
			for i := range mailNesting {
				message = fmt.Sprintf("Subject: Forwarded %d times\r\nContent-Type: multipart/mixed; boundary=f%d\r\n\r\n--f%d\r\n\r\n%s\r\n--f%d\r\nContent-Type: message/rfc822\r\n\r\n%s\r\n--f%d--\r\n",
					i+1, i, i, hostileMarker, i, message, i)
			}
			return []byte(message), nil
		}},
		{"parts-flood", func(map[string][]byte) ([]byte, error) {
			return hostileMail("multipart/mixed; boundary=b", mailPart("text/html", "<p>"+hostileMarker+"</p>")+
				strings.Repeat(mailFile("a.txt", "text/plain", []byte("A")), mailParts)), nil
		}},
		{"recipients-flood", func(map[string][]byte) ([]byte, error) {
			return []byte("From: a@example.com\r\nTo: " + strings.Repeat("Someone <someone@example.com>,\r\n ", mailRecipients) + "last@example.com\r\nSubject: " + hostileMarker + "\r\n\r\nA text\r\n"), nil
		}},
		{"header-flood", func(map[string][]byte) ([]byte, error) {
			return []byte("From: a@example.com\r\nSubject: " + strings.Repeat("a", mailHeaderBytes) + "\r\n\r\nA text\r\n"), nil
		}},
		{"encoded-words", func(map[string][]byte) ([]byte, error) {
			return []byte("From: =?utf-8?B?!!!?= <a@example.com>\r\nSubject: =?utf-8?Q?" + strings.Repeat("=F0=9F", 2000) + "?= =?no-such-charset?B?AAAA?= =?utf-8?X?x?= =?\r\nDate: Thu, 99 Foo 99999 99:99:99 +9999\r\n\r\n" + hostileMarker + "\r\n"), nil
		}},
		{"charset-lies", func(map[string][]byte) ([]byte, error) {
			junk := make([]byte, 4096)
			r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // deterministic noise, not a secret
			for i := range junk {
				junk[i] = byte(r.UintN(256)) //nolint:gosec // below 256
			}
			return append([]byte("From: a@example.com\r\nSubject: "+hostileMarker+"\r\nContent-Type: text/html; charset=iso-2022-jp\r\n\r\n"), junk...), nil
		}},
		{"encrypted-smime", func(map[string][]byte) ([]byte, error) {
			cms, err := envelopedCMS()
			return append([]byte("From: a@example.com\r\nSubject: Sealed\r\nContent-Type: application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m\r\nContent-Transfer-Encoding: base64\r\n\r\n"), base64Lines(cms)...), err
		}},
		{"encrypted-pgp", func(map[string][]byte) ([]byte, error) {
			return hostileMail(`multipart/encrypted; protocol="application/pgp-encrypted"; boundary=b`, mailPart("application/pgp-encrypted", "Version: 1")+mailPart("application/octet-stream", hostileArmor)), nil
		}},
		{"encrypted-pgp-inline", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/plain", hostileArmor), nil
		}},
		{"encrypted-forwarded", func(map[string][]byte) ([]byte, error) {
			cms, err := envelopedCMS()
			return hostileMail("multipart/mixed; boundary=b", mailPart("text/plain", hostileMarker)+
				mailPart("message/rfc822", "Subject: Sealed\r\nContent-Type: application/pkcs7-mime; smime-type=enveloped-data\r\nContent-Transfer-Encoding: base64\r\n\r\n"+string(base64Lines(cms)))), err
		}},
		{"remote-resources", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/html; charset=utf-8", hostileRemoteHTML), nil
		}},
		{"script", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/html", `<meta http-equiv="refresh" content="0; url=http://127.0.0.1:9/"><p>`+hostileMarker+`</p><script>document.write("Script ran"); while (true) {}</script><form action="http://127.0.0.1:9/"><input name="a" value="A field"></form><p><a href="javascript:alert(1)">A script behind a link</a></p>`), nil
		}},
		{"file-names", func(map[string][]byte) ([]byte, error) {
			var b strings.Builder
			for _, n := range []string{"../../../../etc/passwd", `..\\..\\windows\\system.ini`, "/etc/passwd", "a%00b.txt", "invoice\u202Efdp.exe", strings.Repeat("long", 2000) + ".txt", ".", "CON", ""} {
				b.WriteString(mailFile(n, "application/octet-stream", []byte("A file")))
			}
			return hostileMail("multipart/mixed; boundary=b", mailPart("text/plain", hostileMarker)+b.String()), nil
		}},
		{"image-pixel-bombs", func(map[string][]byte) ([]byte, error) {
			var body, files strings.Builder
			for i, data := range [][]byte{pngImage(100_000, 100_000, 4), jpegImage(65_500, 65_500), gifImage(65_535, 65_535), pngImage(1, 1<<31-1, 4)} {
				fmt.Fprintf(&body, `<img src="cid:bomb%d" alt="">`, i)
				fmt.Fprintf(&files, "--b\r\nContent-Type: image/png\r\nContent-ID: <bomb%d>\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n", i, base64Lines(data))
			}
			return hostileMail("multipart/related; boundary=b", mailPart("text/html", "<p>"+hostileMarker+"</p>"+body.String())+files.String()), nil
		}},
		{"html-deep-nesting", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/html", strings.Repeat("<div>", deepNesting)+"The deepest text"), nil
		}},
		{"html-deep-tables", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/html", strings.Repeat("<table><tr><td>", structureNesting)+"The deepest cell"), nil
		}},
		{"quotes-deep", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/plain", hostileMarker+"\r\n"+strings.Repeat(">", 1<<20)+" The deepest quote\r\n"), nil
		}},
		{"long-word", func(map[string][]byte) ([]byte, error) {
			return hostileMail("text/plain", strings.Repeat("a", longWord/10)), nil
		}},
	}
	for v := range fuzzVariants {
		docs = append(docs, hostileDoc{fmt.Sprintf("fuzz-%d", v+1), func(base map[string][]byte) ([]byte, error) {
			return mutated(bytes.ReplaceAll(base[mailText], []byte("\n"), []byte("\r\n")), v), nil
		}})
	}
	return append(docs, msgHostile()...)
}

// msgHostile returns the hostile Outlook items.
func msgHostile() []hostileDoc {
	return append([]hostileDoc{
		{"msg-not-an-item", func(map[string][]byte) ([]byte, error) {
			return cfbtest.File(3, []cfbtest.Entry{{Name: "WordDocument", Data: []byte("A compound file of another application")}})
		}},
		{"msg-truncated", func(map[string][]byte) ([]byte, error) {
			data, err := hostileItem(3, "IPM.Note")
			return data[:len(data)/2], err
		}},
		{"msg-chain-cycle", func(map[string][]byte) ([]byte, error) {
			data, err := hostileItem(3, "IPM.Note", cfbtest.Entry{Name: "__substg1.0_10130102", Data: bytes.Repeat([]byte("<p>A body of many sectors</p>"), 1000)})
			if err != nil {
				return nil, err
			}
			// Every sector of a chain names the next one in the allocation
			// table: each that names the one after it names itself.
			le := binary.LittleEndian
			fat := (int(le.Uint32(data[0x4C:])) + 1) << 9
			for i := range 128 {
				if at := fat + 4*i; at+4 <= len(data) && le.Uint32(data[at:]) == uint32(i+1) { //nolint:gosec // below 129
					le.PutUint32(data[at:], uint32(i)) //nolint:gosec // below 128
				}
			}
			return data, nil
		}},
		{"msg-items-deep", func(map[string][]byte) ([]byte, error) {
			s := &msgStorage{}
			err := s.texts(msgText{0x0037, "The deepest item"}, msgText{0x1000, "The deepest text"})
			for i := range mailNesting {
				a, next := &msgStorage{}, &msgStorage{}
				a.number(0x3705, msgInteger, 5) // an embedded message
				a.entries = append(a.entries, cfbtest.Entry{Name: "__substg1.0_3701000D", Entries: s.close(msgItemHeader)})
				err = errors.Join(err, next.texts(msgText{0x001A, "IPM.Note"}, msgText{0x0037, fmt.Sprintf("Forwarded %d times", i+1)}, msgText{0x1000, hostileMarker}))
				next.entries = append(next.entries, cfbtest.Entry{Name: "__attach_version1.0_#00000000", Entries: a.close(msgPartHeader)})
				s = next
			}
			if err != nil {
				return nil, err
			}
			return cfbtest.File(3, s.close(msgFileHeader))
		}},
		{"msg-encrypted", func(map[string][]byte) ([]byte, error) {
			cms, err := envelopedCMS()
			if err != nil {
				return nil, err
			}
			a := &msgStorage{}
			a.number(0x3705, msgInteger, 1)
			a.value(0x3701, msgBinary, cms)
			if err := a.texts(msgText{0x3707, "smime.p7m"}, msgText{0x370E, "application/pkcs7-mime"}); err != nil {
				return nil, err
			}
			return hostileItem(3, "IPM.Note.SMIME", cfbtest.Entry{Name: "__attach_version1.0_#00000000", Entries: a.close(msgPartHeader)})
		}},
		{"msg-rich-text-bomb", func(map[string][]byte) ([]byte, error) {
			// Compressed rich text whose every token repeats the first 16
			// bytes of the dictionary (MS-OXRTFCP, 3.1), behind a control byte
			// for each eight: 17 MiB are 128 MiB of text.
			tokens := bytes.Repeat(append([]byte{0xFF}, bytes.Repeat([]byte{0x00, 0x0E}, 8)...), 1<<20)
			head := binary.LittleEndian.AppendUint32(nil, uint32(len(tokens)+12)) //nolint:gosec // 17 MiB
			head = append(head, 0xFF, 0xFF, 0xFF, 0x7F)
			return hostileItem(4, "IPM.Note", cfbtest.Entry{Name: "__substg1.0_10090102", Data: append(append(head, "LZFu\x00\x00\x00\x00"...), tokens...)})
		}},
		{"msg-remote-resources", func(map[string][]byte) ([]byte, error) {
			return hostileItem(3, "IPM.Note", cfbtest.Entry{Name: "__substg1.0_10130102", Data: []byte(hostileRemoteHTML)})
		}},
	}, msgFuzzed()...)
}

// msgFuzzed returns [fuzzVariants] items with noise in their rich text and
// in the properties of a recipient.
func msgFuzzed() []hostileDoc {
	docs := make([]hostileDoc, 0, fuzzVariants)
	for v := range fuzzVariants {
		docs = append(docs, hostileDoc{fmt.Sprintf("msg-fuzz-%d", v+1), func(map[string][]byte) ([]byte, error) {
			// The compound file stays whole: noise in it fails before a
			// property is read.
			p := &msgStorage{}
			p.number(0x0C15, msgInteger, 1)
			if err := p.texts(msgText{0x3001, "Ben Holt"}, msgText{0x3003, "ben@example.com"}); err != nil {
				return nil, err
			}
			p.fixed = mutated(bytes.Repeat(p.fixed, 16), v)
			return hostileItem(3, "IPM.Note",
				cfbtest.Entry{Name: "__substg1.0_10090102", Data: uncompressedRTF(string(mutated([]byte(hostileRichText), v)))},
				cfbtest.Entry{Name: "__recip_version1.0_#00000000", Entries: p.close(msgPartHeader)})
		}})
	}
	return docs
}

// hostileRemoteHTML is a body that asks for every kind of resource of the
// network and of the machine that converts it.
const hostileRemoteHTML = `<link rel="stylesheet" href="http://127.0.0.1:9/hostile.css"><style>@import "https://127.0.0.1:9/more.css"; @font-face { font-family: far; src: url(http://127.0.0.1:9/far.woff2) } p { font-family: far; background: url(http://127.0.0.1:9/back.png) }</style>` +
	`<p>` + hostileMarker + `</p><img src="http://127.0.0.1:9/pixel.gif" width="1" height="1"><img src="//127.0.0.1:9/hostile.png"><img src="file:///etc/passwd"><img src="../../../../../../etc/passwd">` +
	`<iframe src="file:///etc/passwd"></iframe><iframe src="http://127.0.0.1:9/"></iframe><object data="file:///etc/passwd" type="text/plain"></object><table background="http://127.0.0.1:9/table.png"><tr><td>A cell</td></tr></table>`

// hostileRichText is a body Outlook keeps as HTML in rich text (MS-OXRTFEX),
// for noise to break.
const hostileRichText = `{\rtf1\ansi\ansicpg1252\fromhtml1 \deff0{\fonttbl{\f0\fcharset0 Arial;}{\f1\fcharset128 MS Gothic;}}{\*\htmltag64 <p style="color: #26587c">}The caf\'e9 {\f1 \'8a\'43} opens \u8364?8{\*\htmltag72 </p>}\htmlrtf\par\htmlrtf0{\*\htmltag64 <ul><li>}one{\*\htmltag72 </li></ul>}\bin4 abcd}`

// hostileArmor is an OpenPGP message in its armor (RFC 9580, 6.2), of no key.
const hostileArmor = "-----BEGIN PGP MESSAGE-----\r\n\r\nhQEMA0hvc3RpbGVBAQf/Zm9yIG5vIGtleQ==\r\n=AAAA\r\n-----END PGP MESSAGE-----\r\n"

// hostileMail returns the message of a content type and a content.
func hostileMail(contentType, content string) []byte {
	return []byte("From: a@example.com\r\nTo: b@example.com\r\nSubject: Hostile\r\nMIME-Version: 1.0\r\nContent-Type: " + contentType + "\r\n\r\n" + content)
}

// mailBoundary names the i-th nested boundary of multipart-deep, the outer
// one for -1.
func mailBoundary(i int) string {
	if i < 0 {
		return "b"
	}
	return fmt.Sprintf("n%d", i)
}

// mailPart returns a part between the boundaries "b".
func mailPart(contentType, content string) string {
	return "--b\r\nContent-Type: " + contentType + "\r\n\r\n" + content + "\r\n"
}

// mailFile returns an attachment between the boundaries "b".
func mailFile(name, contentType string, data []byte) string {
	return "--b\r\nContent-Type: " + contentType + "\r\nContent-Disposition: attachment; filename=\"" + name + "\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + string(base64Lines(data)) + "\r\n"
}

// base64Lines returns data in base64, in the lines of 76 characters MIME
// asks for (RFC 2045, 6.8).
func base64Lines(data []byte) []byte {
	text := base64.StdEncoding.EncodeToString(data)
	var b bytes.Buffer
	for len(text) > 76 {
		b.WriteString(text[:76] + "\r\n")
		text = text[76:]
	}
	b.WriteString(text)
	return b.Bytes()
}

// envelopedCMS returns a CMS message of the enveloped-data type (RFC 5652, 6)
// that no key opens.
func envelopedCMS() ([]byte, error) {
	return asn1.Marshal(struct {
		Type    asn1.ObjectIdentifier
		Content []int `asn1:"explicit,tag:0"`
	}{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3}, []int{0, 1, 2, 3}})
}

// hostileItem returns the Outlook item of a class with entries, in a compound
// file of a major version: 3, the one Outlook writes, holds 7 MiB, and 4 more.
func hostileItem(version uint16, class string, entries ...cfbtest.Entry) ([]byte, error) {
	s := &msgStorage{}
	if err := s.texts(msgText{0x001A, class}, msgText{0x0037, "Hostile"}, msgText{0x0042, "Ada Marsh"}); err != nil {
		return nil, err
	}
	s.entries = append(s.entries, entries...)
	return cfbtest.File(version, s.close(msgFileHeader))
}
