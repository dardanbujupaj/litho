package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the font obfuscation of EPUB derives its key with SHA-1 (EPUB 3.3, 4.4.3); it protects nothing here
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The files of META-INF the converter reads (EPUB 3.3, 4.2.6), and those
// that tell a copy-protected book: a DRM system's rights, reserved by the
// specification (4.2.6.3.5), Apple's and Readium LCP's.
const (
	containerPath  = "META-INF/container.xml"
	encryptionPath = "META-INF/encryption.xml"
	rightsPath     = "META-INF/rights.xml"
	sinfPath       = "META-INF/sinf.xml"
	licensePath    = "META-INF/license.lcpl"
)

// The algorithms that obfuscate a font (EPUB 3.3, 4.4.4; Adobe's older one).
// They keep no key from the reader: the package holds what restores the font.
const (
	idpfObfuscation  = "http://www.idpf.org/2008/embedding"
	adobeObfuscation = "http://ns.adobe.com/pdf/enc#RC"
)

// The bytes at the start of a font each algorithm changes (EPUB 3.3, 4.4.3).
const (
	idpfObfuscated  = 1040
	adobeObfuscated = 1024
)

// bookPackage is the zip container of a book (EPUB 3.3, 4.3), read as the
// file system the HTML converter takes its resources from. A file is found
// by its path, else by its path in another letter case or Unicode
// normalization form ([foldPath]), or as it is written in the archive before its
// percent-encoding is decoded. It is safe for concurrent use.
type bookPackage struct {
	files map[string]*zip.File
	// folded maps the [foldPath] of the path of each file to its path.
	folded map[string]string
	// keys holds the key of each obfuscated font by path, with how many
	// bytes it changes.
	keys map[string]obfuscation

	// ctx is the conversion's, which the package does not outlive, and mem its
	// memory budget, which bounds what one file inflates to.
	ctx context.Context //nolint:containedctx // see above: [fs.FS] has none to take
	mem *limits.Budget
}

// obfuscation restores one font.
type obfuscation struct {
	key []byte
	n   int
}

// openPackage reads the central directory of the book src holds. The
// mimetype entry is not checked: a book whose first entry is another one, or
// that has none, opens in every reading system. maxParsed caps the
// compressed bytes of the parts a conversion parses, zero for no cap.
func openPackage(ctx context.Context, src *office.Source, maxParsed int64) (*bookPackage, error) {
	mem := limits.BudgetFrom(ctx)
	zr, err := office.OpenZip(mem, src, src.Size())
	if err != nil {
		return nil, err
	}
	if err := office.CheckParsedBytes(zr.File, maxParsed); err != nil {
		return nil, err
	}
	p := &bookPackage{ctx: ctx, mem: mem, files: make(map[string]*zip.File, len(zr.File)), folded: make(map[string]string, len(zr.File)), keys: map[string]obfuscation{}}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		name := cleanPath(f.Name)
		if _, dup := p.files[name]; dup || name == "" {
			continue
		}
		p.files[name] = f
		if low := foldPath(name); p.folded[low] == "" {
			p.folded[low] = name
		}
	}
	return p, nil
}

// cleanPath returns the path of a package entry from the root of the
// package, which no name leaves: "../a" is "a".
func cleanPath(name string) string {
	return strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, `\`, "/")), "/")
}

// foldPath returns name as two names of one file compare (EPUB 3.3, 4.2.3):
// archives made on a Mac hold "é" as a letter and its accent, where the book
// writes one character.
func foldPath(name string) string { return norm.NFC.String(strings.ToLower(name)) }

// find returns the path of the file name names, "" when the package holds
// none.
func (p *bookPackage) find(name string) string {
	name = cleanPath(name)
	if p.files[name] != nil {
		return name
	}
	if at := p.folded[foldPath(name)]; at != "" {
		return at
	}
	if enc := (&url.URL{Path: name}).EscapedPath(); enc != name && p.files[enc] != nil {
		return enc
	}
	return ""
}

// has reports whether the package holds the file name.
func (p *bookPackage) has(name string) bool { return p.find(name) != "" }

// Open implements [fs.FS].
func (p *bookPackage) Open(name string) (fs.File, error) {
	fail := func(err error) (fs.File, error) { return nil, &fs.PathError{Op: "open", Path: name, Err: err} }
	if !fs.ValidPath(name) {
		return fail(fs.ErrInvalid)
	}
	at := p.find(name)
	if at == "" {
		return fail(fs.ErrNotExist)
	}
	rc, err := p.files[at].Open()
	if err != nil {
		return fail(fmt.Errorf("%w: %w", office.ErrMalformed, err))
	}
	r := &entry{ctx: p.ctx, name: path.Base(at), rc: rc, size: int64(min(p.files[at].UncompressedSize64, math.MaxInt64))} //nolint:gosec // fits int64: at most MaxInt64
	ob, ok := p.keys[at]
	if !ok {
		return r, nil
	}
	defer r.Close() // read-only: a close error loses nothing
	data, err := office.ReadEntry(p.ctx, p.mem, r, at, p.files[at].CompressedSize64, p.files[at].UncompressedSize64)
	if err != nil {
		return fail(err)
	}
	ob.restore(data)
	return &entry{ctx: p.ctx, name: path.Base(at), rc: io.NopCloser(bytes.NewReader(data)), size: int64(len(data))}, nil
}

// restore undoes the obfuscation of the font data in place: a XOR of its
// first bytes with the key, repeated (EPUB 3.3, 4.4.3).
func (o obfuscation) restore(data []byte) {
	if len(o.key) == 0 {
		return
	}
	for i := range min(o.n, len(data)) {
		data[i] ^= o.key[i%len(o.key)]
	}
}

// document reads the file at name, an XML document of the package. Its bytes
// are charged to the memory budget; release gives them back.
func (p *bookPackage) document(name string) (data []byte, release func(), err error) {
	name = cleanPath(name)
	f, err := p.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close() // read-only: a close error loses nothing
	zf := p.files[p.find(name)]
	data, held, err := office.HoldEntry(p.ctx, p.mem, f, name, zf.CompressedSize64, zf.UncompressedSize64)
	if err != nil {
		p.mem.Release(held)
		return nil, nil, err
	}
	return data, func() { p.mem.Release(held) }, nil
}

// entry reads a file as it inflates, until ctx ends. It is an [fs.File] and its own
// [fs.FileInfo], whose size is the one the archive declares.
type entry struct {
	ctx  context.Context //nolint:containedctx // the conversion's, which the entry does not outlive
	name string
	rc   io.ReadCloser
	size int64
}

func (e *entry) Read(b []byte) (int, error) {
	if err := e.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := e.rc.Read(b)
	if err != nil && err != io.EOF { // a failed read may wrap it
		return n, fmt.Errorf("%w: reading the package entry %s: %w", office.ErrMalformed, warn.Shown(e.name), err)
	}
	return n, err // io.EOF ends the entry and must stay unwrapped
}

func (e *entry) Close() error               { return e.rc.Close() }
func (e *entry) Stat() (fs.FileInfo, error) { return e, nil }
func (e *entry) Name() string               { return e.name }
func (e *entry) Size() int64                { return e.size }
func (e *entry) Mode() fs.FileMode          { return 0o444 }
func (e *entry) ModTime() time.Time         { return time.Time{} }
func (e *entry) IsDir() bool                { return false }
func (e *entry) Sys() any                   { return nil }

// errProtected refuses a copy-protected book. litho holds no key to one and
// looks for none.
func errProtected(why string) error {
	return fmt.Errorf("%w: the book is copy-protected (%s): only its reading system opens it", office.ErrEncrypted, why)
}

// checkProtection fails with an error wrapping [office.ErrEncrypted] for a
// book whose content is encrypted or whose reading a DRM system controls,
// and records the fonts that are obfuscated, whose keys [bookPackage.unlock]
// derives. An encryption.xml that does not parse is one the converter cannot
// tell the content is readable from: it fails too.
func (p *bookPackage) checkProtection(ctx context.Context) (map[string]string, error) {
	for _, f := range []string{rightsPath, sinfPath, licensePath} {
		if p.has(f) {
			return nil, errProtected("it holds " + f)
		}
	}
	if !p.has(encryptionPath) {
		return nil, nil
	}
	data, release, err := p.document(encryptionPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", encryptionPath, err)
	}
	defer release()
	root, err := parseXML(ctx, data, false)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", encryptionPath, err)
	}
	fonts := map[string]string{}
	for _, d := range descendants(root, "EncryptedData") {
		algorithm := ""
		if m := child(d, "EncryptionMethod"); m != nil {
			algorithm = strings.TrimSpace(attr(m, "Algorithm"))
		}
		for _, ref := range descendants(d, "CipherReference") {
			uri := strings.TrimSpace(attr(ref, "URI"))
			if dec, err := url.PathUnescape(uri); err == nil {
				uri = dec
			}
			if algorithm != idpfObfuscation && algorithm != adobeObfuscation || !isFontFile(uri) {
				return nil, errProtected("encryption.xml encrypts " + warn.Shown(uri))
			}
			if at := p.find(uri); at != "" {
				fonts[at] = algorithm
			}
		}
	}
	return fonts, nil
}

// isFontFile reports whether name is that of a font, the only resource an
// obfuscation may cover (EPUB 3.3, 4.4.1).
func isFontFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".ttf", ".otf", ".ttc", ".otc", ".woff", ".woff2":
		return true
	}
	return false
}

// unlock derives the keys of the obfuscated fonts from the identifiers of
// the book: unique is the one the package document names as its own, all
// lists every one (EPUB 3.3, 4.4.2: the SHA-1 of the unique identifier
// without its white space; Adobe's: the bytes of the book's UUID).
func (p *bookPackage) unlock(fonts map[string]string, unique string, all []string) {
	sum := sha1.Sum([]byte(strings.Map(func(r rune) rune { //nolint:gosec // see the import
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, unique)))
	var uuid []byte
	for _, id := range slices.Concat([]string{unique}, all) {
		id = strings.TrimSpace(id)
		if i := strings.LastIndexByte(id, ':'); i >= 0 {
			id = id[i+1:]
		}
		if b, err := hex.DecodeString(strings.ReplaceAll(id, "-", "")); err == nil && len(b) == 16 {
			uuid = b
			break
		}
	}
	for name, algorithm := range fonts {
		if algorithm == idpfObfuscation {
			p.keys[name] = obfuscation{key: sum[:], n: idpfObfuscated}
		} else {
			p.keys[name] = obfuscation{key: uuid, n: adobeObfuscated}
		}
	}
}
