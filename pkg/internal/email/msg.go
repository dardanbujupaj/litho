package email

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/cfb"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The properties of an item the reader uses, by identifier (MS-OXPROPS, 2).
const (
	propMessageClass       = 0x001A
	propSubject            = 0x0037
	propClientSubmitTime   = 0x0039
	propRepresentingName   = 0x0042
	propRepresentingType   = 0x0064
	propRepresentingEmail  = 0x0065
	propTransportHeaders   = 0x007D
	propRecipientType      = 0x0C15
	propSenderName         = 0x0C1A
	propSenderType         = 0x0C1E
	propSenderEmail        = 0x0C1F
	propDisplayCc          = 0x0E03
	propDisplayTo          = 0x0E04
	propDeliveryTime       = 0x0E06
	propBody               = 0x1000
	propRTFCompressed      = 0x1009
	propHTML               = 0x1013
	propDisplayName        = 0x3001
	propAddressType        = 0x3002
	propEmail              = 0x3003
	propAttachData         = 0x3701
	propAttachFilename     = 0x3704
	propAttachMethod       = 0x3705
	propAttachLongFilename = 0x3707
	propAttachMIMETag      = 0x370E
	propAttachContentID    = 0x3712
	propAttachLocation     = 0x3713
	propSMTPAddress        = 0x39FE
	propInternetCodepage   = 0x3FDE
	propMessageCodepage    = 0x3FFD
	propSenderSMTP         = 0x5D01
	propRepresentingSMTP   = 0x5D02
)

// The types of a property's value (MS-OXCDATA, 2.11.1).
const (
	typeObject  = "000D"
	typeString8 = "001E"
	typeUnicode = "001F"
	typeBinary  = "0102"
)

// The names of the storages and streams of an item (MS-OXMSG, 2.2 and 2.4).
const (
	propertyStream   = "__properties_version1.0"
	valuePrefix      = "__substg1.0_"
	recipientPrefix  = "__recip_version1.0_"
	attachmentPrefix = "__attach_version1.0_"
)

// The lengths of the header of a property stream (MS-OXMSG, 2.4.1): that of
// a file, of a message in another, and of a recipient or an attachment.
const (
	fileHeader  = 32
	innerHeader = 24
	partHeader  = 8
)

// attachOLEObject is the PidTagAttachMethod of an object of another
// application (MS-OXCMSG, 2.2.2.9), a storage as an attached message is.
const attachOLEObject = 6

// ReadMSG reads src, a message Outlook saved (MS-OXMSG). The message reads its
// files from src and is closed before it.
func ReadMSG(ctx context.Context, src *office.Source, o Options) (_ *Message, _ []typeset.Warning, err error) {
	f, err := cfb.Read(ctx, src, src.Size())
	if err != nil {
		return nil, nil, err
	}
	r := newReading(ctx, o)
	defer func() { err = r.end(err) }()
	if err := r.mem.ChargeUnits(f.TableBytes(), 1, "the tables of the message"); err != nil {
		return nil, nil, err
	}
	r.streams = src.Size()
	root := f.Root()
	if _, ok := root.Size(propertyStream); !ok {
		return nil, nil, fmt.Errorf("%w: a compound file that is no Outlook item", office.ErrMalformed)
	}
	m, err := r.item(root, fileHeader, 0)
	if err != nil {
		return nil, nil, err
	}
	m.decoded = r.decoded
	return m, r.warnings, nil
}

// errOverlap refuses streams that hold more than the file: a file whose
// streams share sectors would else be read many times over.
var errOverlap = fmt.Errorf("%w: the streams of the item are longer than its file", office.ErrMalformed)

// takeStream counts n bytes of a stream to the length of the source.
func (r *reading) takeStream(n int64) error {
	if n > r.streams {
		return errOverlap
	}
	r.streams -= n
	return nil
}

// object is an item, a recipient or an attachment: a storage of properties.
type object struct {
	*reading
	s *cfb.Storage
	// fixed holds the values of the properties of a fixed length, by tag.
	fixed map[uint32]uint64
	// codepage is the charset of its 8-bit strings, "" for unknown.
	codepage string
}

// object reads the property stream of s, after a header of skip bytes.
func (r *reading) object(s *cfb.Storage, skip int, codepage string) (*object, error) {
	o := &object{reading: r, s: s, fixed: map[uint32]uint64{}, codepage: codepage}
	b, err := o.stream(propertyStream)
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	for b = b[min(skip, len(b)):]; len(b) >= 16; b = b[16:] {
		o.fixed[le.Uint32(b)] = le.Uint64(b[8:])
	}
	return o, nil
}

// stream returns the bytes of a stream of o, nil when there is none or it
// does not read, with a warning.
func (o *object) stream(name string) ([]byte, error) {
	n, ok := o.s.Size(name)
	if !ok {
		return nil, nil
	}
	if err := o.takeStream(n); err != nil {
		return nil, err
	}
	if n > 2*o.MaxTextBytes {
		// UTF-16 takes two bytes for one of a text at most.
		return nil, limits.InputPast(o.MaxTextBytes, fmt.Errorf("%w: a text of the message passes %d bytes", limits.ErrInputTooLarge, o.MaxTextBytes))
	}
	// The caller makes a text of it, which is charged for good, and drops it.
	if err := o.mem.ChargeUnits(n, 1, "the text of the message"); err != nil {
		return nil, err
	}
	defer o.mem.Release(n)
	b, _, err := o.s.Stream(o.ctx, name)
	if err != nil {
		if !errors.Is(err, office.ErrMalformed) {
			return nil, err
		}
		o.warn(warn.PartMalformed, warn.Omitted, "a value of the item does not read, and is left out")
		return nil, nil
	}
	return b, nil
}

// integer returns the 32-bit integer property id, 0 for none.
func (o *object) integer(id uint32) uint32 {
	return uint32(o.fixed[id<<16|0x0003] & 0xFFFFFFFF)
}

// time returns the date property id, the zero time for none.
func (o *object) time(id uint32) time.Time {
	// FILETIME counts the tenths of a microsecond since 1601.
	const epoch = 116_444_736_000_000_000
	v := o.fixed[id<<16|0x0040]
	if v < epoch || v > 1<<62 {
		return time.Time{}
	}
	d := int64(v - epoch) // bounded above
	t := time.Unix(d/1e7, d%1e7*100).UTC()
	if t.Year() > 9999 {
		return time.Time{}
	}
	return t
}

// valueName returns the name of the stream of the property id of a type.
func valueName(id uint32, typ string) string {
	return fmt.Sprintf("%s%04X%s", valuePrefix, id, typ)
}

// text returns the string property id, "" for none.
func (o *object) text(id uint32) (string, error) {
	b, err := o.stream(valueName(id, typeUnicode))
	if err != nil {
		return "", err
	}
	if len(b) >= 2 {
		return strings.TrimRight(utf16Text(b), "\x00"), nil
	}
	b, err = o.stream(valueName(id, typeString8))
	if err != nil || len(b) == 0 {
		return "", err
	}
	return o.decodeCharset(bytes.TrimRight(b, "\x00"), o.codepage), nil
}

// line returns the string property id as a line of a header shows it.
func (o *object) line(id uint32) (string, error) {
	s, err := o.text(id)
	return clean(s), err
}

// firstLine returns the first of the properties ids that is not empty.
func (o *object) firstLine(ids ...uint32) (string, error) {
	for _, id := range ids {
		if s, err := o.line(id); err != nil || s != "" {
			return s, err
		}
	}
	return "", nil
}

// utf16Text returns b, UTF-16LE, as UTF-8.
func utf16Text(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// codepageCharset returns the charset of a Windows code page, "" for one
// that names none.
func codepageCharset(cp uint32) string {
	switch cp {
	case 0:
		return ""
	case 65001:
		return "utf-8"
	case 1200:
		return "utf-16le"
	case 20127:
		return "us-ascii"
	case 20866:
		return "koi8-r"
	case 21866:
		return "koi8-u"
	case 10000:
		return "macintosh"
	case 932:
		return "shift_jis"
	case 936:
		return "gbk"
	case 949, 51949:
		return "euc-kr"
	case 950:
		return "big5"
	case 50220, 50221, 50222:
		return "iso-2022-jp"
	case 51932, 20932:
		return "euc-jp"
	case 54936:
		return "gb18030"
	}
	if cp > 28590 && cp <= 28606 {
		return "iso-8859-" + strconv.FormatUint(uint64(cp-28590), 10)
	}
	if cp >= 1250 && cp <= 1258 || cp == 874 {
		return "windows-" + strconv.FormatUint(uint64(cp), 10)
	}
	return "cp" + strconv.FormatUint(uint64(cp), 10)
}

// item reads the message s holds, in depth others.
func (r *reading) item(s *cfb.Storage, skip, depth int) (*Message, error) {
	o, err := r.object(s, skip, "")
	if err != nil {
		return nil, err
	}
	internet := codepageCharset(o.integer(propInternetCodepage))
	if o.codepage = codepageCharset(o.integer(propMessageCodepage)); o.codepage == "" {
		o.codepage = internet
	}
	m := &Message{}
	w := &walker{reading: r, m: m}
	if m.Subject, err = o.line(propSubject); err != nil {
		return nil, err
	}
	if err := o.people(m); err != nil {
		return nil, err
	}
	class, err := o.line(propMessageClass)
	if err != nil {
		return nil, err
	}
	class = strings.ToUpper(class)
	if kind, ok := strings.CutPrefix(class, "IPM."); ok {
		switch kind, _, _ = strings.Cut(kind, "."); kind {
		case "NOTE", "POST", "REPORT":
		default:
			r.warn(warn.ContentUnsupported, warn.Omitted, "the item is no message but an Outlook item of class %s: its own fields are left out", warn.Shown(class))
		}
	}
	signed := strings.HasPrefix(class, "IPM.NOTE.SMIME")
	for _, name := range s.Storages() {
		if !strings.HasPrefix(name, attachmentPrefix) {
			continue
		}
		if w.parts++; w.parts > maxParts {
			w.warn(warn.LimitReached, warn.Omitted, "the message has more than %d parts: the rest is left out", maxParts)
			break
		}
		a, err := r.object(s.Storage(name), partHeader, o.codepage)
		if err != nil {
			return nil, err
		}
		if signed {
			// The one file of such a message is its content (MS-OXOSMIME, 2.1).
			signed = false
			if done, err := w.signedItem(a, class, depth); err != nil {
				return nil, err
			} else if done {
				continue
			}
		}
		if err := w.attachment(a, depth); err != nil {
			return nil, err
		}
	}
	if len(m.Body) == 0 {
		if err := w.itemBody(o, internet); err != nil {
			return nil, err
		}
	}
	w.settle()
	if err := m.checkEncrypted(); err != nil {
		return nil, err
	}
	return m, nil
}

// people reads who o is from and to, and when it was sent.
func (o *object) people(m *Message) error {
	raw, err := o.text(propTransportHeaders)
	if err != nil {
		return err
	}
	// A message that came from the network keeps the header it had there,
	// which alone tells the zone it was sent from.
	h, _ := o.messageHeader(held([]byte(raw + "\r\n\r\n")))
	if date := h.get("date"); date != "" {
		if t, noZone, ok := parseDate(date); ok {
			m.Date, m.NoZone = t, noZone
		}
	}
	for _, id := range []uint32{propClientSubmitTime, propDeliveryTime} {
		if m.Date.IsZero() {
			m.Date = o.time(id)
		}
	}

	from, err := o.mailbox(propRepresentingName, propRepresentingSMTP, propRepresentingEmail, propRepresentingType)
	if err != nil {
		return err
	}
	if from == (Address{}) {
		if from, err = o.mailbox(propSenderName, propSenderSMTP, propSenderEmail, propSenderType); err != nil {
			return err
		}
	}
	if listed := o.addresses(h["from"]); len(listed) > 0 && from.Email == "" {
		m.From = listed
	} else if from != (Address{}) {
		m.From = []Address{from}
	}

	met := 0
	for _, name := range o.s.Storages() {
		if !strings.HasPrefix(name, recipientPrefix) {
			continue
		}
		if met++; met > maxAddresses {
			o.warn(warn.LimitReached, warn.Omitted, "the message has more than %d recipients: the rest is left out", maxAddresses)
			break
		}
		p, err := o.object(o.s.Storage(name), partHeader, o.codepage)
		if err != nil {
			return err
		}
		a, err := p.mailbox(propDisplayName, propSMTPAddress, propEmail, propAddressType)
		if err != nil {
			return err
		}
		if a == (Address{}) {
			continue
		}
		// MS-OXCMSG, 2.2.3.1.2: 1 To, 2 Cc, 3 Bcc.
		switch p.integer(propRecipientType) & 0xF {
		case 1:
			m.To = append(m.To, a)
		case 2:
			m.Cc = append(m.Cc, a)
		}
	}
	if len(m.To) == 0 && len(m.Cc) == 0 {
		if m.To, m.Cc = o.addresses(h["to"]), o.addresses(h["cc"]); len(m.To) == 0 && len(m.Cc) == 0 {
			if m.To, err = o.names(propDisplayTo); err != nil {
				return err
			}
			m.Cc, err = o.names(propDisplayCc)
		}
	}
	return err
}

// mailbox returns an address from the properties of its name, its SMTP
// address, its address and the type of that one. An address of a type of
// its own, as those of an Exchange directory, is no mailbox.
func (o *object) mailbox(name, smtp, email, typ uint32) (Address, error) {
	var a Address
	var err error
	if a.Name, err = o.line(name); err != nil {
		return a, err
	}
	a.Name = trimSingleQuotes(a.Name)
	if a.Email, err = o.line(smtp); err != nil || a.Email != "" {
		return a, err
	}
	kind, err := o.line(typ)
	if err != nil {
		return a, err
	}
	address, err := o.line(email)
	if strings.EqualFold(kind, "SMTP") || kind == "" && strings.Contains(address, "@") {
		a.Email = address
	}
	return a, err
}

// names returns the names a display list holds, between semicolons.
func (o *object) names(id uint32) ([]Address, error) {
	s, err := o.line(id)
	var out []Address
	for name := range strings.SplitSeq(s, ";") {
		if name = strings.TrimSpace(name); name != "" && len(out) < maxAddresses {
			out = append(out, Address{Name: name})
		}
	}
	return out, err
}

// value returns the binary property id and its length, nil for none.
func (o *object) value(id uint32) (opener, int64, error) {
	name := valueName(id, typeBinary)
	n, ok := o.s.Size(name)
	if !ok {
		return nil, 0, nil
	}
	if err := o.takeStream(n); err != nil {
		return nil, 0, err
	}
	s := o.s
	return func(ctx context.Context) (io.Reader, error) {
		r, _, err := s.Open(ctx, name)
		if err != nil {
			return nil, err
		}
		return r, nil
	}, n, nil
}

// attachment adds the attachment a to the files of the message, or to the
// messages it forwards.
func (w *walker) attachment(a *object, depth int) error {
	name, err := a.firstLine(propAttachLongFilename, propAttachFilename, propDisplayName)
	if err != nil {
		return err
	}
	mimeType, err := a.line(propAttachMIMETag)
	if err != nil {
		return err
	}
	mimeType = strings.ToLower(mimeType)
	n := len(w.m.Attachments) + 1
	inner := a.s.Storage(valueName(propAttachData, typeObject))
	switch method := a.integer(propAttachMethod); {
	case inner != nil && method != attachOLEObject:
		if depth+1 >= maxDepth {
			w.warn(warn.LimitReached, warn.Omitted, "messages nest deeper than %d: the deepest are left out", maxDepth)
			return nil
		}
		m, err := w.item(inner, innerHeader, depth+1)
		if e := asEncrypted(err); e != nil {
			w.encryptedItem(e, name)
			return nil
		}
		if err != nil {
			return err
		}
		if m.Subject != "" {
			// A subject is no path: its slashes stay.
			name = strings.NewReplacer("/", "-", `\`, "-").Replace(m.Subject)
		}
		w.m.Attachments = append(w.m.Attachments, Attachment{
			Name: fileName(name+".msg", "", n), MIMEType: "application/vnd.ms-outlook", Size: inner.TotalSize(), Message: m,
		})
		return nil
	case inner != nil:
		w.warn(warn.ContentUnsupported, warn.Omitted, "the object %q, of another application, is left out", warn.Shown(name))
		return nil
	}
	content, size, err := a.value(propAttachData)
	if err != nil {
		return err
	}
	if content == nil {
		w.warn(warn.ContentUnsupported, warn.Omitted, "the attachment %q is a link to a file that is not in the message", warn.Shown(name))
		return nil
	}
	if mimeType == typePGPVersion {
		w.pgp = true
		return nil
	}
	w.m.Attachments = append(w.m.Attachments, Attachment{Name: fileName(name, mimeType, n), MIMEType: mimeType, Size: size, content: content})
	w.markPGP()
	id, err := a.line(propAttachContentID)
	if err != nil {
		return err
	}
	location, err := a.line(propAttachLocation)
	if err != nil {
		return err
	}
	if id = strings.Trim(id, "<> "); id != "" || location != "" {
		w.candidates = append(w.candidates, w.candidate(id, location))
	}
	return nil
}

// signedItem reads the content of an S/MIME item from its one file a: an
// Internet message for a clear signature, a CMS message otherwise
// (MS-OXOSMIME, 2.1.2 and 2.1.3). done is false for a file that is neither.
func (w *walker) signedItem(a *object, class string, depth int) (done bool, err error) {
	name := valueName(propAttachData, typeBinary)
	n, ok := a.s.Size(name)
	if !ok {
		return false, nil
	}
	if err := w.takeStream(n); err != nil {
		return false, err
	}
	content, _, err := a.s.Open(w.ctx, name)
	if err != nil {
		return false, err
	}
	raw := span{at: content, n: n}
	if strings.HasPrefix(class, "IPM.NOTE.SMIME.MULTIPARTSIGNED") {
		h, body := w.splitHeader(raw)
		if h["content-type"] == nil {
			// It is read again as the file it is.
			w.streams += n
			return false, nil
		}
		return true, w.part(part{h: h, raw: body}, depth+1, true)
	}
	return true, w.smime(part{h: header{}, raw: raw}, mediaType{value: "application/pkcs7-mime"}, identity, "", depth, true)
}

// itemBody reads the body of o: its HTML, plain or in rich text, else its
// text, else the text of its rich text. internet is the charset of the
// HTML.
func (w *walker) itemBody(o *object, internet string) error {
	html, err := o.stream(valueName(propHTML, typeBinary))
	if err != nil {
		return err
	}
	if len(html) == 0 {
		if html, err = o.stream(valueName(propHTML, typeString8)); err != nil {
			return err
		}
	}
	var text string
	if len(html) > 0 {
		if err := w.takeText(len(html)); err != nil {
			return err
		}
		if internet == "" || internet == "us-ascii" {
			internet = declaredCharset(html)
		}
		text = w.decodeCharset(html, internet)
	} else if text, err = o.text(propHTML); err != nil {
		return err
	}
	if showsSomething(strings.NewReader(text)) {
		w.m.Body = []Section{{HTML: text}}
		return nil
	}

	compressed, err := o.stream(valueName(propRTFCompressed, typeBinary))
	if err != nil {
		return err
	}
	var rich richText
	if len(compressed) > 0 {
		rtf, ok := decompressRTF(compressed, w.MaxTextBytes-w.taken)
		if err := w.takeText(len(rtf)); err != nil {
			return err
		}
		if !ok {
			w.warn(warn.PartMalformed, warn.Approximated, "the rich text of the message is cut short")
		}
		if rich, err = w.readRTF(rtf); err != nil {
			return err
		}
	}
	if rich.source == rtfFromHTML && showsSomething(strings.NewReader(rich.text)) {
		w.m.Body = []Section{{HTML: rich.text}}
		return nil
	}

	plain, err := o.text(propBody)
	if err != nil {
		return err
	}
	if err := w.takeText(len(plain)); err != nil {
		return err
	}
	if strings.TrimSpace(plain) == "" {
		plain = rich.text
	}
	if strings.TrimSpace(plain) == "" {
		return nil
	}
	if rich.source == rtfOwn {
		w.warn(warn.ContentUnsupported, warn.Approximated, "the message is in rich text: it prints as plain text, without its formatting")
	}
	w.m.Body = []Section{{Text: plain}}
	return nil
}
