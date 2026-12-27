package email

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// contents returns what a message shows and the bytes of all that a conversion
// reads of it.
func contents(m *Message) string {
	ctx := context.Background()
	var b strings.Builder
	b.WriteString(show(m))
	files := m.Files(ctx)
	for i := range m.related {
		data, err := fs.ReadFile(files, relatedName(i))
		fmt.Fprintf(&b, "part %d %q %v\n", i, data, err)
	}
	for _, a := range m.Attachments {
		if a.Message != nil {
			b.WriteString(contents(a.Message))
			continue
		}
		data, err := dataOf(a)
		fmt.Fprintf(&b, "%q %v\n", data, err)
		if a.Name == "" || err == nil && int64(len(data)) != a.Size {
			fmt.Fprintf(&b, "WRONG: attachment %q has %d bytes, its size says %d\n", a.Name, len(data), a.Size)
		}
	}
	return b.String()
}

func dataOf(a Attachment) ([]byte, error) {
	r, err := a.Open(context.Background())
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

type reader = func(context.Context, *office.Source, Options) (*Message, []typeset.Warning, error)

// readBoth reads data with read, from memory and then from a file on disk with
// everything decoded on disk too, and fails for two results that differ, and for
// a file left behind.
func readBoth(ctx context.Context, read reader, data []byte, o Options) (*Message, []typeset.Warning, error) {
	m, warnings, err := read(ctx, office.NewSource(data), o)
	dir, mkErr := os.MkdirTemp("", "litho-email-test-*")
	if mkErr != nil {
		return nil, nil, mkErr
	}
	defer os.RemoveAll(dir)
	src, srcErr := office.ReadSource(context.Background(), bytes.NewReader(data), office.SourceOptions{Hold: 1, Dir: dir})
	if srcErr != nil {
		return nil, nil, srcErr
	}
	o.Hold, o.TempDir = 1, dir
	onDisk, diskWarnings, diskErr := read(ctx, src, o)
	switch {
	case (err == nil) != (diskErr == nil) || err != nil && err.Error() != diskErr.Error():
		return nil, nil, fmt.Errorf("from memory: %w, from disk: %w", err, diskErr)
	case err == nil:
		if a, b := contents(m), contents(onDisk); a != b || strings.Contains(a, "WRONG") {
			return nil, nil, fmt.Errorf("from memory:\n%s\nfrom disk:\n%s", a, b)
		}
		if !reflect.DeepEqual(warnings, diskWarnings) {
			return nil, nil, fmt.Errorf("from memory %v, from disk %v", warnings, diskWarnings)
		}
		if err := onDisk.Close(); err != nil {
			return nil, nil, err
		}
	}
	if err := src.Close(); err != nil {
		return nil, nil, err
	}
	if left, _ := os.ReadDir(dir); len(left) > 0 {
		return nil, nil, fmt.Errorf("%d temporary files left", len(left))
	}
	return m, warnings, err
}

func readEML(ctx context.Context, data []byte, o Options) (*Message, []typeset.Warning, error) {
	return readBoth(ctx, ReadEML, data, o)
}

func readMSG(ctx context.Context, data []byte, o Options) (*Message, []typeset.Warning, error) {
	return readBoth(ctx, ReadMSG, data, o)
}

// expected reports an error of a source, and not of [readBoth].
func expected(err error) bool {
	for _, target := range []error{office.ErrMalformed, office.ErrEncrypted, limits.ErrInputTooLarge} {
		if errors.Is(err, target) {
			return !strings.HasPrefix(err.Error(), "from memory")
		}
	}
	return err == nil
}

func FuzzReadEML(f *testing.F) {
	full := string(crlf(testHead + "Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/html; charset=koi8-r\nContent-Transfer-Encoding: quoted-printable\n\n<img src=3D\"cid:i\">=C1\n--b\nContent-Type: image/png; name*0*=utf-8''%C3; name*1=x\nContent-ID: <i>\nContent-Transfer-Encoding: base64\n\nUE5H\n--b\nContent-Type: message/rfc822\n\nSubject: =?utf-8?B?w6k=?=\n\nx\n--b--\n"))
	f.Add([]byte(full))
	f.Add([]byte(full[:len(full)/2]))
	f.Add(crlf(testHead + "Content-Type: application/pkcs7-mime\nContent-Transfer-Encoding: base64\n\nMIAGCSqGSIb3DQEHAqCA\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, _, err := readEML(context.Background(), data, Options{MaxTextBytes: 1 << 20}); !expected(err) {
			t.Fatal(err)
		}
	})
}

func FuzzReadMSG(f *testing.F) {
	full := testMSG(f, uni(propBody, "x"))
	f.Add(full)
	f.Add(full[:len(full)/2])
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, _, err := readMSG(context.Background(), data, Options{MaxTextBytes: 1 << 20}); !expected(err) {
			t.Fatal(err)
		}
	})
}

func FuzzReadRTF(f *testing.F) {
	f.Add([]byte("0000\xff\xff\x00\x00MELA0000" + `{\rtf1\ansicpg1251\fromhtml1 {\*\htmltag64 <p>}\htmlrtf x\htmlrtf0 \u1088?\'cf}`))
	f.Add([]byte("0000\xff\xff\x00\x00LZFu0000\x03\x00\x0a\x00rcpg125B2"))
	f.Fuzz(func(t *testing.T, data []byte) {
		const limit = 1 << 20
		rtf, _ := decompressRTF(data, limit)
		if len(rtf) > limit+17 && string(data[8:12]) == rtfCompressed {
			t.Fatalf("%d bytes past the limit", len(rtf))
		}
		if _, err := newReading(context.Background(), Options{}).readRTF(rtf); err != nil {
			t.Fatal(err)
		}
	})
}
