package recent

import (
	"slices"
	"testing"
)

// TestCacheDropsTheLeastRecent pins which values give way: those used longest
// ago, as many as the limit asks for, and never the one being put.
func TestCacheDropsTheLeastRecent(t *testing.T) {
	t.Parallel()
	var c Cache[string, int]
	kept := func() []string {
		var keys []string
		for e := c.order.Front(); e != nil; e = e.Next() {
			keys = append(keys, e.Value.(entry[string, int]).key)
		}
		return keys
	}
	c.Put("a", 1, 40, 100)
	c.Put("b", 2, 40, 100)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Errorf(`Get("a") = %d, %v, want 1, true`, v, ok)
	}
	if v, ok := GetWritten(&c, []byte("a")); !ok || v != 1 {
		t.Errorf(`GetWritten("a") = %d, %v, want 1, true`, v, ok)
	}
	if _, ok := GetWritten(&c, []byte("c")); ok {
		t.Error(`GetWritten("c") found a value never put`)
	}
	c.Put("c", 3, 40, 100)
	if got := kept(); !slices.Equal(got, []string{"c", "a"}) {
		t.Errorf("kept %v, want c and a, used since b", got)
	}
	if _, ok := c.Get("b"); ok {
		t.Error("b is still kept")
	}
	c.Put("large", 4, 1000, 100)
	if got := kept(); !slices.Equal(got, []string{"large"}) {
		t.Errorf("kept %v, want the value past the limit alone", got)
	}
	c.Shrink(100)
	if got := kept(); len(got) != 0 || c.Held() != 0 || len(c.entries) != 0 {
		t.Errorf("Shrink left %v, %d bytes", got, c.Held())
	}
}
