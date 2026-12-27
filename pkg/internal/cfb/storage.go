package cfb

import (
	"context"
	"io"
	"math"
	"slices"
	"strings"
)

// Storage is a directory of a compound file. Names compare without their
// case (MS-CFB, 2.6.4). A Storage and the others of its file serve one
// goroutine at a time.
type Storage struct {
	f        *File
	streams  map[string]dirEntry
	storages map[string]uint32
	opened   map[string]*Storage
}

// Root returns the root storage of f. A call after the first returns an
// empty one, as an entry belongs to one storage.
func (f *File) Root() *Storage {
	if f.taken == nil {
		f.taken = make([]bool, len(f.dir))
	}
	return f.storage(f.dir[0].child)
}

// storage reads the red-black tree of entries under id (MS-CFB, 2.6.4).
func (f *File) storage(id uint32) *Storage {
	s := &Storage{f: f, streams: map[string]dirEntry{}, storages: map[string]uint32{}, opened: map[string]*Storage{}}
	stack := []uint32{id}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == noStream || uint64(id) >= uint64(len(f.dir)) || f.taken[id] {
			continue
		}
		f.taken[id] = true
		e := f.dir[id]
		name := strings.ToLower(e.name)
		switch e.objType {
		case typeStream:
			if _, ok := s.streams[name]; !ok {
				s.streams[name] = e
			}
		case typeStorage:
			if _, ok := s.storages[name]; !ok {
				s.storages[name] = e.child
			}
		}
		stack = append(stack, e.left, e.right)
	}
	return s
}

// Storages returns the names of the storages in s, in lower case and in
// order.
func (s *Storage) Storages() []string {
	names := make([]string, 0, len(s.storages))
	for name := range s.storages {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Storage returns the storage in s named name, nil for none.
func (s *Storage) Storage(name string) *Storage {
	name = strings.ToLower(name)
	if o := s.opened[name]; o != nil {
		return o
	}
	child, ok := s.storages[name]
	if !ok {
		return nil
	}
	o := s.f.storage(child)
	s.opened[name] = o
	return o
}

// Size returns the length of the stream in s named name, and false when
// there is none.
func (s *Storage) Size(name string) (int64, bool) {
	e, ok := s.streams[strings.ToLower(name)]
	return int64(min(e.size, math.MaxInt64)), ok
}

// TotalSize returns the length of the streams in s and in the storages in it.
func (s *Storage) TotalSize() int64 {
	total := int64(0)
	for stack := []*Storage{s}; len(stack) > 0; {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for name := range s.streams {
			n, _ := s.Size(name)
			if n > math.MaxInt64-total {
				return math.MaxInt64
			}
			total += n
		}
		for name := range s.storages {
			stack = append(stack, s.Storage(name))
		}
	}
	return total
}

// Stream returns the bytes of the stream in s named name, and false when
// there is none.
func (s *Storage) Stream(ctx context.Context, name string) ([]byte, bool, error) {
	e, ok := s.streams[strings.ToLower(name)]
	if !ok {
		return nil, false, nil
	}
	b, err := s.f.read(ctx, e)
	return b, true, err
}

// Open returns a reader of the stream in s named name, and false when there
// is none. It holds where the stream lies, no byte of it.
func (s *Storage) Open(ctx context.Context, name string) (*io.SectionReader, bool, error) {
	e, ok := s.streams[strings.ToLower(name)]
	if !ok {
		return nil, false, nil
	}
	r, err := s.f.open(ctx, e)
	return r, true, err
}
