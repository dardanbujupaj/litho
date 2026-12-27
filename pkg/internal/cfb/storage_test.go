package cfb

import (
	"context"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotenberg/litho/internal/cfbtest"
)

func TestStorage(t *testing.T) {
	big := testRand(3)(5000)
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{
		{Name: "A", Data: []byte("root")},
		{Name: "Dir", Entries: []cfbtest.Entry{
			{Name: "A", Data: []byte("inner")},
			{Name: "Deep", Entries: []cfbtest.Entry{{Name: "Big", Data: big}}},
		}},
		{Name: "Other", Entries: []cfbtest.Entry{{Name: "C", Data: []byte("c")}}},
	})
	f, err := readBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	root := f.Root()
	if got := root.Storages(); !slices.Equal(got, []string{"dir", "other"}) {
		t.Errorf("storages %q", got)
	}
	dir := root.Storage("DIR")
	for _, tc := range []struct {
		s    *Storage
		name string
		want string
	}{{root, "a", "root"}, {dir, "A", "inner"}, {dir.Storage("deep"), "big", string(big)}, {root.Storage("other"), "c", "c"}} {
		got, ok, err := tc.s.Stream(context.Background(), tc.name)
		if err != nil || !ok || string(got) != tc.want {
			t.Errorf("stream %s: %d bytes, %v, %v", tc.name, len(got), ok, err)
		}
		if n, ok := tc.s.Size(tc.name); !ok || n != int64(len(tc.want)) {
			t.Errorf("size of %s: %d, %v", tc.name, n, ok)
		}
	}
	if _, ok, _ := root.Stream(context.Background(), "c"); ok || root.Storage("missing") != nil {
		t.Error("an entry of another storage, or a missing one, was found")
	}
	if dir != root.Storage("dir") {
		t.Error("a storage opened again is another one")
	}
	if got := dir.TotalSize(); got != int64(5+len(big)) {
		t.Errorf("total size %d", got)
	}
}

// TestStorage_Shared points the children of a storage at the root's: each
// entry then belongs to the first storage alone, so no walk repeats.
func TestStorage_Shared(t *testing.T) {
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{
		{Name: "A", Data: []byte("a")},
		{Name: "Dir", Entries: []cfbtest.Entry{{Name: "B", Data: []byte("b")}}},
	})
	le := binary.LittleEndian
	dirOff := (int(le.Uint32(doc[0x30:])) + 1) * 512
	le.PutUint32(doc[dirOff+2*dirEntryBytes+0x4C:], 1)
	f, err := readBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	dir := f.Root().Storage("dir")
	if _, ok := dir.Size("a"); ok || len(dir.Storages()) > 0 {
		t.Error("the storage holds the root's entries")
	}
}
