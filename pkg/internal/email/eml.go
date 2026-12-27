package email

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/cfb"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// messageFields are fields of which a message has at least one. Any text
// with a colon in its first line reads as a header: a source without one
// of these is not a message.
var messageFields = []string{
	"from", "to", "cc", "subject", "date", "sender", "reply-to", "received", "return-path", "delivered-to",
	"message-id", "mime-version", "content-type",
}

// ReadEML reads src, an Internet message. The message reads its files from src
// and is closed before it.
func ReadEML(ctx context.Context, src *office.Source, o Options) (_ *Message, _ []typeset.Warning, err error) {
	if bytes.HasPrefix(src.Head(len(cfb.Signature)), cfb.Signature) {
		return nil, nil, fmt.Errorf("%w: the source is an Outlook .msg file, not an .eml file", office.ErrMalformed)
	}
	r := newReading(ctx, o)
	defer func() { err = r.end(err) }()
	whole, err := sourceSpan(ctx, src)
	if err != nil {
		return nil, nil, err
	}
	h, body := r.messageHeader(whole)
	if r.failed == nil && !slices.ContainsFunc(messageFields, func(f string) bool { return h[f] != nil }) {
		return nil, nil, fmt.Errorf("%w: no header of a message", office.ErrMalformed)
	}
	m, err := r.message(h, body, 0)
	if err != nil {
		return nil, nil, err
	}
	m.decoded = r.decoded
	return m, r.warnings, nil
}

// end returns the error of a reading that err ended: that of the source that
// did not read, which the reader took for its end. It closes what a reading that
// failed decoded.
func (r *reading) end(err error) error {
	if r.failed != nil {
		err = r.failed
	}
	if err != nil {
		_ = closeAll(r.decoded) // err is the one to report
	}
	return err
}

// messageHeader returns the header of the message s holds and its body.
// It skips what files put before it: a byte order mark, empty lines, and
// the "From " line of a mailbox file (RFC 4155).
func (r *reading) messageHeader(s span) (header, span) {
	const mark = "\uFEFF"
	if bytes.HasPrefix(r.peek(s, 0, len(mark)), []byte(mark)) {
		s = s.from(int64(len(mark)))
	}
	for at := int64(0); ; {
		b := r.peek(s, at, 1)
		blank := len(b) - len(bytes.TrimLeft(b, "\r\n"))
		at += int64(blank)
		if blank == 0 || blank < len(b) {
			s = s.from(at)
			break
		}
	}
	if b := r.peek(s, 0, len(">From ")); bytes.HasPrefix(b, []byte("From ")) || bytes.HasPrefix(b, []byte(">From ")) {
		_, next := r.line(s, 0)
		s = s.from(next)
	}
	return r.splitHeader(s)
}

// message reads the message of header h and content body, forwarded by depth
// others.
func (r *reading) message(h header, body span, depth int) (*Message, error) {
	m := &Message{
		Subject: clean(r.decodeWords(h.get("subject"))),
		From:    r.addresses(h["from"]),
		To:      r.addresses(h["to"]),
		Cc:      r.addresses(h["cc"]),
		Lang:    clean(h.get("content-language")),
	}
	if len(m.From) == 0 {
		m.From = r.addresses(h["sender"])
	}
	m.Lang, _, _ = strings.Cut(m.Lang, ",")
	if date := h.get("date"); date != "" {
		t, noZone, ok := parseDate(date)
		if ok {
			m.Date, m.NoZone = t, noZone
		} else {
			m.RawDate = clean(r.decodeWords(prefix(date, maxDateBytes)))
		}
	}
	w := &walker{reading: r, m: m}
	if err := w.part(part{h: h, raw: body}, depth, true); err != nil {
		return nil, err
	}
	w.settle()
	if err := m.checkEncrypted(); err != nil {
		return nil, err
	}
	return m, nil
}

// part is a MIME entity: its header and its content, still encoded.
type part struct {
	h   header
	raw span
	// fallback is the type of a part that names none, "" for text/plain
	// (RFC 2046, 5.1.5: message/rfc822 in a digest).
	fallback string
	// related marks a part of a multipart/related beside its root.
	related bool
}

// walker sorts the parts of one message into its body and its files.
type walker struct {
	*reading
	m *Message
	// candidates are the parts the body may name by URL: which it does is
	// known once the whole body is read.
	candidates []candidate
	// pgp is set once a part said that the next one is encrypted with
	// OpenPGP.
	pgp bool
	// ranks holds what [walker.rank] told of the parts in several.
	ranks map[spanKey]int
}

// candidate is a part that is a resource of the body when the body names
// it, and an attachment otherwise.
type candidate struct {
	res resource
	// at is its place among the attachments, section its place in the
	// body when it is a picture shown there, -1 for none.
	at, section int
	// styling marks a style sheet or a font sent beside the body, never an
	// attachment.
	styling bool
}

// part sorts p, nested depth deep. shown says that its text belongs to the
// body: false for the parts of an alternative another one stands in for,
// whose files are kept.
func (w *walker) part(p part, depth int, shown bool) error {
	if err := cmp.Or(w.failed, w.ctx.Err()); err != nil {
		return err
	}
	if w.parts++; w.parts > maxParts {
		w.warn(warn.LimitReached, warn.Omitted, "the message has more than %d parts: the rest is left out", maxParts)
		return nil
	}
	fallback := p.fallback
	if fallback == "" {
		fallback = "text/plain"
	}
	ct := w.parseMediaType(p.h.get("content-type"))
	if !strings.Contains(ct.value, "/") {
		ct.value = fallback
	}
	disposition := w.parseMediaType(p.h.get("content-disposition"))
	name := disposition.params["filename"]
	if name == "" {
		name = ct.params["name"]
	}
	enc := w.transferOf(p.h.get("content-transfer-encoding"))
	attached := disposition.value == "attachment"
	kind, _, _ := strings.Cut(ct.value, "/")

	if kind == "multipart" || ct.value == "message/rfc822" || ct.value == "message/global" {
		if err := w.admit(depth); err != nil {
			return err
		}
	}
	switch {
	case kind == "multipart":
		return w.multipart(p, ct, enc, depth, shown)
	case ct.value == "message/rfc822" || ct.value == "message/global":
		return w.forwarded(p, enc, name, depth)
	case ct.value == "application/pkcs7-mime" || ct.value == "application/x-pkcs7-mime":
		return w.smime(p, ct, enc, name, depth, shown)
	case (ct.value == "text/html" || ct.value == "text/plain") && !attached && !p.related && (name == "" || len(w.m.Body) == 0):
		if !shown {
			return nil
		}
		return w.text(p, ct, enc)
	case ct.value == "text/x-amp-html" && !attached:
		// The dynamic form of a body the message holds in HTML too.
		return nil
	case ct.value == typePGPVersion:
		w.pgp = true
		return nil
	}
	if strings.EqualFold(name, "winmail.dat") || ct.value == "application/ms-tnef" {
		w.warn(warn.ContentUnsupported, warn.Omitted, "winmail.dat holds the message's files in Outlook's own format, which is not read: it is attached as it is")
	}
	w.file(p, enc, ct.value, name, attached, shown)
	return nil
}

// text adds p, a text or HTML part, to the body.
func (w *walker) text(p part, ct mediaType, enc transfer) error {
	data, err := w.bodyText(p.raw, enc)
	if err != nil {
		return err
	}
	charset := ct.params["charset"]
	if ct.value == "text/html" {
		if charset == "" {
			charset = declaredCharset(data)
		}
		text := w.decodeCharset(data, charset)
		if strings.TrimSpace(text) == "" {
			return nil
		}
		w.m.Body = append(w.m.Body, Section{HTML: text, Base: contentLocation(p.h)})
		return nil
	}
	text := w.decodeCharset(data, charset)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	w.m.Body = append(w.m.Body, Section{
		Text:   text,
		Flowed: strings.EqualFold(ct.params["format"], "flowed"),
		DelSp:  strings.EqualFold(ct.params["delsp"], "yes"),
	})
	return nil
}

// contentLocation returns the URL a Content-Location field names (RFC 2557,
// 4.2), its folding removed.
func contentLocation(h header) string {
	return strings.Join(strings.Fields(h.get("content-location")), "")
}

// contentID returns the identifier of a Content-ID field.
func contentID(h header) string {
	return strings.Trim(strings.TrimSpace(h.get("content-id")), "<>")
}

// declaredCharset returns the charset an HTML document declares in its
// first bytes, "" for none.
func declaredCharset(data []byte) string {
	head := strings.ToLower(string(data[:min(len(data), 2048)]))
	i := strings.Index(head, "charset")
	if i < 0 {
		return ""
	}
	v := strings.TrimLeft(head[i+len("charset"):], " \t\r\n")
	v, ok := strings.CutPrefix(v, "=")
	if !ok {
		return ""
	}
	v = strings.TrimLeft(v, " \t\r\n\"'")
	if end := strings.IndexAny(v, "\"'>;/ \t\r\n"); end >= 0 {
		v = v[:end]
	}
	return v
}

// picture reports a type of picture the body can draw in place.
func picture(mimeType string) bool { return strings.HasPrefix(mimeType, "image/") }

// file adds p, neither text of the body nor a container, to the
// attachments. It is a resource of the body instead when the body names it,
// and a picture sent in line is shown where it stands.
func (w *walker) file(p part, enc transfer, mimeType, name string, attached, shown bool) {
	w.attach(p, enc, mimeType, name)
	c := w.candidate(contentID(p.h), contentLocation(p.h))
	resourceType := picture(mimeType) || mimeType == "text/css" || strings.HasPrefix(mimeType, "font/")
	if p.related && resourceType && !picture(mimeType) {
		// The style sheets and fonts of a saved page name each other: none is
		// a file its reader looks for.
		c.styling = true
	}
	if picture(mimeType) && !attached && shown {
		c.section = len(w.m.Body)
		name := w.m.Attachments[c.at].Name
		w.m.Body = append(w.m.Body, Section{Picture: name, Name: name})
	}
	if c.section >= 0 || resourceType && (c.res.id != "" || c.res.location != "") {
		w.candidates = append(w.candidates, c)
	}
}

// candidate returns the last attachment as one the body may name by id or
// location.
func (w *walker) candidate(id, location string) candidate {
	last := len(w.m.Attachments) - 1
	a := w.m.Attachments[last]
	return candidate{at: last, section: -1, res: resource{id: id, location: location, mimeType: a.MIMEType, content: a.content, size: a.Size}}
}

// attach adds p to the attachments as a file.
func (w *walker) attach(p part, enc transfer, mimeType, name string) {
	w.m.Attachments = append(w.m.Attachments, Attachment{
		Name:     fileName(name, mimeType, len(w.m.Attachments)+1),
		MIMEType: mimeType,
		Size:     w.size(p.raw, enc),
		content:  func(ctx context.Context) (io.Reader, error) { return enc.reader(ctx, p.raw), nil },
	})
	w.markPGP()
}

// markPGP marks the last attachment as encrypted when the part before it said
// that it is.
func (w *walker) markPGP() {
	if w.pgp {
		w.pgp = false
		w.m.Attachments[len(w.m.Attachments)-1].Encrypted = encryptionPGP
	}
}

// forwarded adds p, a message, to the attachments.
func (w *walker) forwarded(p part, enc transfer, name string, depth int) error {
	raw, err := w.open(p.raw, enc)
	if err != nil {
		return err
	}
	h, body := w.messageHeader(raw)
	if len(h) == 0 {
		w.warn(warn.PartMalformed, warn.Approximated, "a forwarded message does not read: it is attached as it is")
		w.attach(p, enc, "message/rfc822", name)
		return nil
	}
	m, err := w.message(h, body, depth+1)
	encrypted := asEncrypted(err)
	if err != nil && encrypted == nil {
		return err
	}
	if name == "" {
		if s := clean(w.decodeWords(h.get("subject"))); s != "" {
			// A subject is no path: its slashes stay.
			name = strings.NewReplacer("/", "-", `\`, "-").Replace(s) + ".eml"
		}
	}
	if encrypted != nil {
		w.attach(p, enc, "message/rfc822", name)
		w.m.Attachments[len(w.m.Attachments)-1].Encrypted = encrypted.kind
		return nil //nolint:nilerr // The message is a file of the one that forwards it.
	}
	w.m.Attachments = append(w.m.Attachments, Attachment{
		Name:     fileName(name, "message/rfc822", len(w.m.Attachments)+1),
		MIMEType: "message/rfc822",
		Size:     raw.n,
		Message:  m,
		content:  func(ctx context.Context) (io.Reader, error) { return raw.reader(ctx), nil },
	})
	return nil
}

// multipart sorts the parts of p by its subtype (RFC 2046, 5.1; RFC 2387;
// RFC 1847).
func (w *walker) multipart(p part, ct mediaType, enc transfer, depth int, shown bool) error {
	raw, err := w.open(p.raw, enc)
	if err != nil {
		return err
	}
	bodies := w.split(raw, ct.params["boundary"])
	if bodies == nil {
		w.warn(warn.PartMalformed, warn.Approximated, "a part in several has no boundary that is found: it is read as text")
		return w.part(part{h: header{}, raw: raw}, depth+1, shown)
	}
	parts := make([]part, len(bodies))
	for i, b := range bodies {
		h, content := w.splitHeader(b)
		parts[i] = part{h: h, raw: content}
	}
	switch ct.value {
	case "multipart/alternative":
		return w.alternative(parts, depth, shown)
	case "multipart/related":
		return w.related(parts, ct, depth, shown)
	case "multipart/signed":
		// The second part is the signature of the first (RFC 1847, 2.1).
		if len(parts) > 1 {
			parts = append(parts[:1:1], parts[2:]...)
		}
	case "multipart/encrypted":
		for _, q := range parts {
			if t := w.parseMediaType(q.h.get("content-type")); t.value != typePGPVersion {
				w.pgp = true
				w.attach(q, w.transferOf(q.h.get("content-transfer-encoding")), t.value, "encrypted.asc")
			}
		}
		return nil
	case "multipart/digest":
		for i := range parts {
			parts[i].fallback = "message/rfc822"
		}
	}
	for _, q := range parts {
		if err := w.part(q, depth+1, shown); err != nil {
			return err
		}
	}
	return nil
}

// alternative shows the best of parts, forms of one text: the last one with
// HTML in it, else the last with plain text. The files of the others are
// kept.
func (w *walker) alternative(parts []part, depth int, shown bool) error {
	best, rank := -1, 0
	for i, p := range parts {
		if n := w.rank(p, depth+1); n > 0 && n >= rank {
			best, rank = i, n
		}
	}
	for i, p := range parts {
		if err := w.part(p, depth+1, shown && i == best); err != nil {
			return err
		}
	}
	return nil
}

// rank tells how good a form of a text p is: 2 for HTML that shows
// something, 1 for plain text, 0 for another content.
func (w *walker) rank(p part, depth int) int {
	ct := w.parseMediaType(p.h.get("content-type"))
	switch {
	case ct.value == "text/html":
		enc := w.transferOf(p.h.get("content-transfer-encoding"))
		if !showsSomething(io.LimitReader(enc.reader(w.ctx, p.raw), w.MaxTextBytes)) {
			return 0
		}
		return 2
	case ct.value == "text/plain" || ct.value == "":
		return 1
	case strings.HasPrefix(ct.value, "multipart/") && w.admit(depth) == nil:
		// Each level of parts nested in one another asks again for those below.
		key := p.raw.key()
		if n, ok := w.ranks[key]; ok {
			return n
		}
		best := 0
		for _, b := range w.split(p.raw, ct.params["boundary"]) {
			h, content := w.splitHeader(b)
			best = max(best, w.rank(part{h: h, raw: content}, depth+1))
		}
		if w.ranks == nil {
			w.ranks = map[spanKey]int{}
		}
		w.ranks[key] = best
		return best
	}
	return 0
}

// showsSomething reports HTML with a text or a picture in its body. Some
// applications write an empty HTML form beside a full text.
func showsSomething(src io.Reader) bool {
	z := dom.NewTokenizer(src)
	skip := atom.Atom(0)
	for {
		switch z.Next() {
		case dom.ErrorToken:
			return false
		case dom.TextToken:
			if skip == 0 && len(bytes.TrimSpace(bytes.ReplaceAll(z.Text(), []byte("&nbsp;"), nil))) > 0 {
				return true
			}
		case dom.StartTagToken, dom.SelfClosingTagToken:
			name, _ := z.TagName()
			a := atom.Lookup(name)
			if a == atom.Img || a == atom.Svg {
				return true
			}
			if a == atom.Style || a == atom.Script || a == atom.Title {
				skip = a
			}
		case dom.EndTagToken:
			if name, _ := z.TagName(); atom.Lookup(name) == skip {
				skip = 0
			}
		case dom.CommentToken, dom.DoctypeToken:
		}
	}
}

// related shows the root of parts, the first or the one the start parameter
// names, and keeps the others for it to name (RFC 2387, 3.2).
func (w *walker) related(parts []part, ct mediaType, depth int, shown bool) error {
	root := 0
	if start := strings.Trim(ct.params["start"], "<> "); start != "" {
		for i, p := range parts {
			if contentID(p.h) == start {
				root = i
				break
			}
		}
	}
	for i, p := range parts {
		p.related = i != root
		if err := w.part(p, depth+1, shown && i == root); err != nil {
			return err
		}
	}
	return nil
}

// split returns the parts of raw between the delimiter lines of boundary
// (RFC 2046, 5.1.1), nil for none. A last part without its closing
// delimiter ends with raw. Without a boundary of that name, the first line
// of raw that starts with "--" and comes again names it.
func (r *reading) split(raw span, boundary string) []span {
	boundary = strings.TrimRight(boundary, " \t")
	if boundary != "" {
		if parts := r.cutParts(raw, []byte("--"+boundary)); parts != nil {
			return parts
		}
	}
	for at := int64(0); at < raw.n; {
		l, rest := r.line(raw, at)
		at = rest
		l = bytes.TrimRight(l, " \t")
		if len(l) <= 4 || !bytes.HasPrefix(l, []byte("--")) {
			continue
		}
		// Only the first is tried, so a text full of dashes is not searched
		// again for each of its lines.
		l = bytes.Clone(l)
		if name, _ := r.line(raw, rest); bytes.IndexByte(name, ':') > 0 && r.find(raw, rest, l) >= 0 {
			r.warn(warn.PartMalformed, warn.Approximated, "a part in several does not name its boundary: the one its lines show is taken")
			return r.cutParts(raw, l)
		}
		break
	}
	return nil
}

// cutParts returns the parts of raw between the lines delimiter starts, nil
// when there is none.
func (r *reading) cutParts(raw span, delimiter []byte) []span {
	var parts []span
	start := int64(-1)
	// ends reports whether the byte before at is c.
	ends := func(at int64, c byte) bool {
		b := r.peek(raw, at-1, 1)
		return len(b) > 0 && b[0] == c
	}
	for at := int64(0); ; {
		i := r.find(raw, at, delimiter)
		if i < 0 {
			break
		}
		at = i + int64(len(delimiter))
		l, after := r.line(raw, at)
		tail := bytes.TrimRight(l, " \t")
		last := bytes.HasPrefix(tail, []byte("--"))
		if len(tail) > 0 && !last {
			// The line of a longer boundary that starts with this one.
			continue
		}
		if i > 0 && !ends(i, '\n') && !ends(i, '\r') {
			continue
		}
		if start >= 0 {
			// The line end before the delimiter belongs to it.
			end := i
			if end > start && ends(end, '\n') {
				end--
			}
			if end > start && ends(end, '\r') {
				end--
			}
			parts = append(parts, raw.cut(start, max(end, start)))
		}
		start = after
		at = start
		if last {
			return parts
		}
		if len(parts) > maxParts {
			return parts
		}
	}
	if start >= 0 && start < raw.n {
		parts = append(parts, raw.from(start))
	}
	return parts
}
