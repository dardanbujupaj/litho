package pdf

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
)

// checksContext ends after a number of checks, so a test places the end of a
// context at each point of a walk in turn.
type checksContext struct {
	context.Context
	left int
}

func (c *checksContext) Err() error {
	if c.left <= 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// TestExtractColorSpaces_CanceledWalkReturnsNoPartialList ends the context at
// each check the walk makes: it returns every use or the context's error,
// never a part of the list with no error.
func TestExtractColorSpaces_CanceledWalkReturnsNoPartialList(t *testing.T) {
	t.Parallel()

	data := colorUsesPDF()
	extract := func(ctx context.Context) (any, error) {
		r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		return r.ExtractColorSpaces(ctx, 1)
	}
	want, err := extract(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for checks := range 100_000 {
		got, err := extract(&checksContext{Context: context.Background(), left: checks})
		if err == nil {
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("after %d checks: %v with no error, want %v", checks, got, want)
			}
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("after %d checks: %v, want context.Canceled", checks, err)
		}
	}
	t.Fatal("the walk never completes")
}
