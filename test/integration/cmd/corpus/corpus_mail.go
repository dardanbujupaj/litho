package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"

	"github.com/gotenberg/litho/internal/cfbtest"
)

const (
	// bookFormat and mailFormat are the last elements of the names of the
	// corpora of EPUB books and of emails.
	bookFormat = "epub"
	mailFormat = "email"
	// msgPrefix starts the name of a fixture built as an Outlook item.
	msgPrefix = "msg-"
	// mailText is the file an Internet message is kept in, its MIME text as
	// it is but for its line ends, and mailItem the description of an
	// Outlook item ([msgItem]).
	mailText = "message.eml"
	mailItem = "message.json"
)

// buildMail returns the email the parts under dir make: ext is "eml" for the
// text of [mailText] with the line ends of RFC 5322, 2.1, or "msg" for the
// item [mailItem] describes.
func buildMail(dir, ext string) ([]byte, error) {
	if ext == "eml" {
		data, err := os.ReadFile(filepath.Join(dir, mailText)) //nolint:gosec // a committed corpus source
		return bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")), err
	}
	entries, err := msgEntries(dir, msgFileHeader)
	if err != nil {
		return nil, err
	}
	return cfbtest.File(3, entries)
}

// msgItem describes an Outlook item (MS-OXMSG) in the terms of its
// properties. A body names a file beside the description.
type msgItem struct {
	Subject string       `json:"subject"`
	From    msgAddress   `json:"from"`
	To      []msgAddress `json:"to,omitempty"`
	Cc      []msgAddress `json:"cc,omitempty"`
	Bcc     []msgAddress `json:"bcc,omitempty"`
	// Sent is PidTagClientSubmitTime, which counts in UTC.
	Sent time.Time `json:"sent"`
	// Headers names the file of PidTagTransportMessageHeaders, the header
	// the message had on the network.
	Headers string `json:"headers,omitempty"`
	// Codepage writes the strings and the HTML in that Windows code page,
	// 1251 or 1252, as older items hold them; 0 writes UTF-16 strings and
	// an HTML body in UTF-8.
	Codepage uint32 `json:"codepage,omitempty"`
	// Text, HTML and RTF name the bodies.
	Text string `json:"text,omitempty"`
	HTML string `json:"html,omitempty"`
	RTF  string `json:"rtf,omitempty"`

	Attachments []msgAttachment `json:"attachments,omitempty"`
}

type msgAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// msgAttachment is a file of the directory, or the item a subdirectory
// describes.
type msgAttachment struct {
	File string `json:"file,omitempty"`
	Type string `json:"type,omitempty"`
	// ID is the Content-ID the HTML body shows a picture by.
	ID   string `json:"id,omitempty"`
	Item string `json:"item,omitempty"`
}

// The lengths of the header of a property stream (MS-OXMSG, 2.4.1): that of
// a file, of an item in another, and of a recipient or an attachment.
const (
	msgFileHeader = 32
	msgItemHeader = 24
	msgPartHeader = 8
)

// The types of the properties written (MS-OXCDATA, 2.11.1).
const (
	msgInteger = 0x0003
	msgString8 = 0x001E
	msgUnicode = 0x001F
	msgTime    = 0x0040
	msgBinary  = 0x0102
)

// msgStorage gathers the properties of an item, a recipient or an
// attachment.
type msgStorage struct {
	fixed   []byte
	entries []cfbtest.Entry
	// encoder writes 8-bit strings, nil for UTF-16.
	encoder *charmap.Charmap
}

func (s *msgStorage) number(id, typ uint32, v uint64) {
	le := binary.LittleEndian
	s.fixed = le.AppendUint32(s.fixed, id<<16|typ)
	s.fixed = le.AppendUint32(s.fixed, 6) // readable and writable
	s.fixed = le.AppendUint64(s.fixed, v)
}

func (s *msgStorage) value(id, typ uint32, data []byte) {
	s.entries = append(s.entries, cfbtest.Entry{Name: fmt.Sprintf("__substg1.0_%04X%04X", id, typ), Data: data})
}

// msgText is a string property.
type msgText struct {
	id uint32
	v  string
}

// texts writes string properties, but for the empty ones.
func (s *msgStorage) texts(list ...msgText) error {
	for _, t := range list {
		switch {
		case t.v == "":
		case s.encoder == nil:
			s.value(t.id, msgUnicode, utf16LE(t.v))
		default:
			data, err := s.encoder.NewEncoder().Bytes([]byte(t.v))
			if err != nil {
				return err
			}
			s.value(t.id, msgString8, data)
		}
	}
	return nil
}

// close returns the entries with the property stream, after a header of
// skip bytes.
func (s *msgStorage) close(skip int) []cfbtest.Entry {
	return append([]cfbtest.Entry{{Name: "__properties_version1.0", Data: append(make([]byte, skip), s.fixed...)}}, s.entries...)
}

// utf16LE returns v in UTF-16LE.
func utf16LE(v string) []byte {
	var data []byte
	for _, u := range utf16.Encode([]rune(v)) {
		data = binary.LittleEndian.AppendUint16(data, u)
	}
	return data
}

// msgCodepages are the encodings of the code pages an item may name.
var msgCodepages = map[uint32]*charmap.Charmap{0: nil, 1251: charmap.Windows1251, 1252: charmap.Windows1252}

// msgEntries returns the streams and storages of the item the directory dir
// describes, its property stream after a header of skip bytes.
func msgEntries(dir string, skip int) ([]cfbtest.Entry, error) {
	data, err := os.ReadFile(filepath.Join(dir, mailItem)) //nolint:gosec // a committed corpus source
	if err != nil {
		return nil, err
	}
	var item msgItem
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&item); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, mailItem), err)
	}
	encoder, ok := msgCodepages[item.Codepage]
	if !ok {
		return nil, fmt.Errorf("%s: no encoder of code page %d", filepath.Join(dir, mailItem), item.Codepage)
	}
	// read returns the file name names, nothing for "".
	read := func(name string) (string, error) {
		if name == "" {
			return "", nil
		}
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a committed corpus source
		return string(data), err
	}
	headers, errHeaders := read(item.Headers)
	text, errText := read(item.Text)
	html, errHTML := read(item.HTML)
	rtf, errRTF := read(item.RTF)
	if err := errors.Join(errHeaders, errText, errHTML, errRTF); err != nil {
		return nil, err
	}

	s := &msgStorage{encoder: encoder}
	if err := s.texts(msgText{0x001A, "IPM.Note"}, msgText{0x0037, item.Subject}, msgText{0x007D, headers}, msgText{0x1000, text},
		msgText{0x0042, item.From.Name}, msgText{0x0064, "SMTP"}, msgText{0x0065, item.From.Email}); err != nil {
		return nil, err
	}
	codepage := uint64(65001)
	if encoder != nil {
		codepage = uint64(item.Codepage)
		s.number(0x3FFD, msgInteger, codepage) // PidTagMessageCodepage
		encoded, err := encoder.NewEncoder().String(html)
		if err != nil {
			return nil, err
		}
		html = encoded
	}
	s.number(0x3FDE, msgInteger, codepage) // PidTagInternetCodepage
	if !item.Sent.IsZero() {
		// A FILETIME counts tenths of a microsecond since 1601.
		const epoch = 116_444_736_000_000_000
		s.number(0x0039, msgTime, uint64(item.Sent.UnixNano()/100+epoch)) //nolint:gosec // a date of this century
	}
	if html != "" {
		s.value(0x1013, msgBinary, []byte(html))
	}
	if rtf != "" {
		s.value(0x1009, msgBinary, uncompressedRTF(rtf))
	}
	n := 0
	for kind, list := range [][]msgAddress{item.To, item.Cc, item.Bcc} {
		for _, a := range list {
			p := &msgStorage{encoder: encoder}
			p.number(0x0C15, msgInteger, uint64(kind+1)) //nolint:gosec // 1 To, 2 Cc, 3 Bcc
			if err := p.texts(msgText{0x3001, a.Name}, msgText{0x3002, "SMTP"}, msgText{0x3003, a.Email}); err != nil {
				return nil, err
			}
			s.entries = append(s.entries, cfbtest.Entry{Name: fmt.Sprintf("__recip_version1.0_#%08X", n), Entries: p.close(msgPartHeader)})
			n++
		}
	}
	for i, a := range item.Attachments {
		p := &msgStorage{encoder: encoder}
		if a.Item != "" {
			inner, err := msgEntries(filepath.Join(dir, a.Item), msgItemHeader)
			if err != nil {
				return nil, err
			}
			p.number(0x3705, msgInteger, 5) // an embedded message (MS-OXCMSG, 2.2.2.9)
			p.entries = append(p.entries, cfbtest.Entry{Name: "__substg1.0_3701000D", Entries: inner})
		} else {
			data, err := read(a.File)
			if err != nil {
				return nil, err
			}
			p.number(0x3705, msgInteger, 1) // by value
			p.value(0x3701, msgBinary, []byte(data))
			if err := p.texts(msgText{0x3707, filepath.Base(a.File)}, msgText{0x370E, a.Type}, msgText{0x3712, a.ID}); err != nil {
				return nil, err
			}
		}
		s.entries = append(s.entries, cfbtest.Entry{Name: fmt.Sprintf("__attach_version1.0_#%08X", i), Entries: p.close(msgPartHeader)})
	}
	return s.close(skip), nil
}

// uncompressedRTF returns the PidTagRtfCompressed value of a rich text kept
// as it is (MS-OXRTFCP, 2.1.3.1).
func uncompressedRTF(rtf string) []byte {
	le := binary.LittleEndian
	b := le.AppendUint32(nil, uint32(len(rtf)+12)) //nolint:gosec // a small committed file
	b = le.AppendUint32(b, uint32(len(rtf)))       //nolint:gosec // a small committed file
	b = append(b, "MELA\x00\x00\x00\x00"...)
	return append(b, rtf...)
}
