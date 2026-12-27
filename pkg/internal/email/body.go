package email

import (
	"context"
	"io"
	"io/fs"
	"net/url"
	"strconv"
	"strings"
	"time"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// settle ends the reading of a message: the parts its body names leave the
// attachments, which then take their final names.
func (w *walker) settle() {
	named := w.m.references()
	drop := map[int]bool{}
	hidden := map[int]bool{}
	for i := range w.candidates {
		c := &w.candidates[i]
		if c.res.id != "" && named["cid:"+c.res.id] || c.res.location != "" && named[c.res.location] {
			c.res.used = true
			if c.section >= 0 {
				hidden[c.section] = true
			}
		}
		if c.res.used || c.styling {
			drop[c.at] = true
		}
		w.m.related = append(w.m.related, &c.res)
		if c.section >= 0 && !c.res.used {
			w.m.Body[c.section].Picture = relatedName(len(w.m.related) - 1)
		}
	}
	attachments := w.m.Attachments[:0:0]
	for i, a := range w.m.Attachments {
		if !drop[i] {
			attachments = append(attachments, a)
		}
	}
	w.m.Attachments = attachments
	body := w.m.Body[:0:0]
	for i, s := range w.m.Body {
		if !hidden[i] {
			body = append(body, s)
		}
	}
	w.m.Body = body
	w.m.uniqueNames()
}

// references returns the URLs of the pictures, style sheets and fonts the
// HTML of m's body names, as the parts of a message are named: a cid: URL
// with its identifier decoded, another as it is written and as it resolves
// against the body's own URL.
func (m *Message) references() map[string]bool {
	out := map[string]bool{}
	for _, s := range m.Body {
		base, err := url.Parse(s.Base)
		if err != nil || s.Base == "" {
			base = nil
		}
		note := func(u string) {
			u = strings.TrimSpace(u)
			if id, ok := cidOf(u); ok {
				out["cid:"+id] = true
				return
			}
			out[u] = true
			if ref, err := url.Parse(u); err == nil && base != nil {
				out[base.ResolveReference(ref).String()] = true
			}
		}
		references(s.HTML, note)
	}
	return out
}

// cidOf returns the identifier a cid: URL names (RFC 2392, 2).
func cidOf(u string) (string, bool) {
	if len(u) < 4 || !strings.EqualFold(u[:4], "cid:") {
		return "", false
	}
	return string(decodePercent(u[4:])), true
}

// references calls note with each URL that src, an HTML document, loads: of
// a picture, a background, a linked style sheet, and those of its CSS.
func references(src string, note func(string)) {
	z := dom.NewTokenizer(strings.NewReader(src))
	style := false
	for {
		switch z.Next() {
		case dom.ErrorToken:
			return
		case dom.TextToken:
			if style {
				cssURLs(string(z.Text()), note)
			}
		case dom.StartTagToken, dom.SelfClosingTagToken:
			name, more := z.TagName()
			tag := atom.Lookup(name)
			style = tag == atom.Style
			for more {
				var key, value []byte
				key, value, more = z.TagAttr()
				switch string(key) {
				case "src", "background", "poster":
					note(string(value))
				case "href", "xlink:href":
					if tag == atom.Link || tag == atom.Image {
						note(string(value))
					}
				case "style":
					cssURLs(string(value), note)
				}
			}
		case dom.EndTagToken:
			style = false
		case dom.CommentToken, dom.DoctypeToken:
		}
	}
}

// cssURLs calls note with the URL of each url() of a style.
func cssURLs(s string, note func(string)) {
	for {
		i := strings.Index(s, "url(")
		if i < 0 {
			return
		}
		s = s[i+len("url("):]
		end := strings.IndexByte(s, ')')
		if end < 0 {
			return
		}
		note(strings.Trim(s[:end], " \t\r\n\"'"))
		s = s[end:]
	}
}

// relatedDir is the directory of [Message.Files] that holds the parts by
// their number.
const relatedDir = "part/"

// relatedName returns the path of the part i of [Message.related].
func relatedName(i int) string { return relatedDir + strconv.Itoa(i) }

// Files holds the parts the body of a message names by URL.
type Files struct {
	ctx   context.Context
	parts []*resource
	// byID and byLocation give the number of a part.
	byID, byLocation map[string]int
}

// Files returns the parts the body of m names, for the conversion of that
// body, whose ctx they read under.
func (m *Message) Files(ctx context.Context) *Files {
	f := &Files{ctx: ctx, parts: m.related, byID: map[string]int{}, byLocation: map[string]int{}}
	for i, r := range m.related {
		if _, ok := f.byID[r.id]; r.id != "" && !ok {
			f.byID[r.id] = i
		}
		if _, ok := f.byLocation[r.location]; r.location != "" && !ok {
			f.byLocation[r.location] = i
		}
	}
	return f
}

// Path returns the path in f of the part the absolute URL u names by its
// Content-ID or its Content-Location (RFC 2392; RFC 2557, 5), "" for none.
func (f *Files) Path(u string) string {
	if id, ok := cidOf(u); ok {
		if i, ok := f.byID[id]; ok {
			return relatedName(i)
		}
		return ""
	}
	if i, ok := f.byLocation[u]; ok {
		return relatedName(i)
	}
	return ""
}

// Open opens a part by the path [Files.Path] gives it, or by a relative
// Content-Location.
func (f *Files) Open(name string) (fs.File, error) {
	i, err := intconv.Atoi(strings.TrimPrefix(name, relatedDir))
	if err != nil || !strings.HasPrefix(name, relatedDir) || i < 0 || i >= len(f.parts) {
		var ok bool
		if i, ok = f.byLocation[name]; !ok {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
	}
	p := f.parts[i]
	return &openPart{f: f, p: p, name: name}, nil
}

// openPart is an open part, decoded when it is first read.
type openPart struct {
	f    *Files
	p    *resource
	name string
	r    io.Reader
}

func (o *openPart) Read(b []byte) (int, error) {
	if o.r == nil {
		r, err := o.p.content(o.f.ctx)
		if err != nil {
			return 0, err
		}
		o.r = r
	}
	return o.r.Read(b)
}

func (o *openPart) Close() error               { return nil }
func (o *openPart) Stat() (fs.FileInfo, error) { return partInfo{o}, nil }

// partInfo describes an open part: a regular file without a date.
type partInfo struct{ o *openPart }

func (i partInfo) Name() string     { return i.o.name }
func (i partInfo) Size() int64      { return i.o.p.size }
func (partInfo) Mode() fs.FileMode  { return 0o444 }
func (partInfo) ModTime() time.Time { return time.Time{} }
func (partInfo) IsDir() bool        { return false }
func (partInfo) Sys() any           { return nil }
