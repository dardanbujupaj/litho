package email

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// What the pieces of a message hold once read, charged to the memory budget:
// a part with its header, its types and its place among the files, a field of a
// header beside its text, a byte of that text with what is decoded of it, an
// address, and a font of a rich text.
const (
	partCost    = 1024
	fieldCost   = 96
	headerCost  = 4
	addressCost = 128
	fontCost    = 64
)

// maxNameRunes caps an attachment's name: a file system's own cap. Not
// spec-mandated.
const maxNameRunes = 200

// Options is the setup of a reader.
type Options struct {
	// Locale tells the encoding of a text that names none, where it is not
	// UTF-8.
	Locale models.Locale
	// MaxTextBytes caps the decoded text of the bodies of a source, its
	// forwarded messages' included.
	MaxTextBytes int64
	// Hold and TempDir say how a message a source holds encoded is held once
	// decoded, as [office.SourceOptions] says of the source.
	Hold    int64
	TempDir string
}

// Message is a message as a mail application shows it. Its files and its
// pictures are read from its source, which outlives it.
type Message struct {
	// From holds the authors, To and Cc the recipients, in the order the
	// message lists them. The blind copies a sender's own copy names are
	// left out, as the recipients never saw them.
	From, To, Cc []Address
	Subject      string
	// Date is when the message was sent, in the zone it was sent from. It
	// is zero when the message names no date or one that does not read,
	// which RawDate then holds.
	Date    time.Time
	RawDate string
	// NoZone is set when Date's zone is not known.
	NoZone bool
	// Lang is the language the message declares, "" for none.
	Lang string
	// Body is what the message shows, in order.
	Body []Section
	// Attachments are the files the message carries and the messages it
	// forwards, in order, without the pictures its body draws.
	Attachments []Attachment
	// related are the parts the body names by URL.
	related []*resource
	// decoded holds what the reader decoded of the source that the files and
	// the pictures are read from, for the message ReadEML or ReadMSG returned.
	decoded []*office.Source
}

// Close gives back the memory and the temporary files of a message that
// [ReadEML] or [ReadMSG] returned. Its files and its pictures do not read
// after it.
func (m *Message) Close() error { return closeAll(m.decoded) }

func closeAll(sources []*office.Source) error {
	errs := make([]error, 0, len(sources))
	for _, s := range sources {
		errs = append(errs, s.Close())
	}
	return errors.Join(errs...)
}

// Address is a mailbox, or a name alone when Email is "".
type Address struct {
	Name, Email string
}

// String returns the address as a header shows it. The mailbox shows
// whenever there is one, whatever its name claims.
func (a Address) String() string {
	switch {
	case a.Email == "":
		return a.Name
	case a.Name == "" || strings.EqualFold(a.Name, a.Email):
		return a.Email
	}
	return a.Name + " <" + a.Email + ">"
}

// Section is a piece of a body.
type Section struct {
	// HTML is an HTML document, RTF a rich text, Text a plain text, Picture
	// the name in the message's [Message.Files] of a picture shown in place.
	// One is set. An RTF is the only section of its body.
	HTML, Text, Picture string
	RTF                 []byte
	// Name is the name of the picture's file.
	Name string
	// Flowed marks a Text in the flowed format, whose lines ending in a
	// space go on in the next (RFC 3676, 4), and DelSp one whose space
	// goes with the line end.
	Flowed, DelSp bool
	// Base is the URL the relative URLs of HTML resolve against, "" for
	// none.
	Base string
}

// Attachment is a file a message carries, or a message it forwards.
type Attachment struct {
	// Name is the file's name, never empty and never a path.
	Name string
	// MIMEType is its type, "" for unknown.
	MIMEType string
	// Size is its size in bytes.
	Size int64
	// Message is the message it is, nil for a file.
	Message *Message
	// Encrypted names the encryption of a file that is a message, or a part
	// of one, which is encrypted: "S/MIME" or "OpenPGP". It is "" for a file
	// that is not.
	Encrypted string

	content opener
}

// opener opens the bytes of a part, read where they lie and decoded as they
// are read.
type opener func(ctx context.Context) (io.Reader, error)

// Open returns a reader of the file's bytes, Size of them. It holds none of
// them, and nothing to close.
func (a Attachment) Open(ctx context.Context) (io.Reader, error) { return a.content(ctx) }

// resource is a part a body may name by URL.
type resource struct {
	// id is its Content-ID without brackets, location its Content-Location,
	// each "" for none.
	id, location string
	mimeType     string
	content      opener
	size         int64
	// used is set once a body names it.
	used bool
}

// reading is what the messages of one source share.
type reading struct {
	Options
	// ctx is the one the reader was called with, which a reading does not
	// outlive: decoding a text charges its budget, deep under the header.
	ctx context.Context
	mem *limits.Budget
	// failed is the first error of a source that does not read.
	failed error
	window window
	// decoded are the parts decoded as sources of their own, held the bytes
	// of those in memory.
	decoded []*office.Source
	held    int64
	// taken counts the bytes of the bodies decoded.
	taken int64
	// streams is how many bytes the streams of a .msg file may still hold.
	streams  int64
	warnings []typeset.Warning
	warned   map[string]bool
}

func newReading(ctx context.Context, o Options) *reading {
	if o.MaxTextBytes <= 0 {
		o.MaxTextBytes = limits.DefaultMaxConvertInputBytes
	}
	return &reading{Options: o, ctx: ctx, mem: limits.BudgetFrom(ctx), warned: map[string]bool{}}
}

// warn records a warning, once for each message.
func (r *reading) warn(code warn.Code, effect warn.Effect, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if r.warned[msg] {
		return
	}
	r.warned[msg] = true
	r.warnings = append(r.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// admit returns why the reading stops, nil for none, once a container depth
// deep is opened: a part in several, a forwarded message or a group of a rich
// text, 0 deep when nothing holds it.
func (r *reading) admit(depth int) error {
	if limit := r.mem.Limits().MaxConvertDepth; depth >= limit && r.failed == nil {
		r.failed = limits.TooDeep(limit)
	}
	return cmp.Or(r.failed, r.ctx.Err())
}

// hold charges count pieces of the message to the budget, cost bytes each. A
// refusal ends the reading.
func (r *reading) hold(count int, cost int64, what string) bool {
	err := r.mem.ChargeUnits(int64(count), cost, what)
	if err != nil && r.failed == nil {
		r.failed = err
	}
	return err == nil
}

// takeText charges n bytes of body text to the source's cap and to the
// budget.
func (r *reading) takeText(n int) error {
	r.taken += int64(n)
	if r.taken > r.MaxTextBytes {
		return limits.InputPast(r.MaxTextBytes, fmt.Errorf("%w: the text of the message passes %d bytes", limits.ErrInputTooLarge, r.MaxTextBytes))
	}
	return r.mem.ChargeUnits(int64(n), 1, "the text of the message")
}
