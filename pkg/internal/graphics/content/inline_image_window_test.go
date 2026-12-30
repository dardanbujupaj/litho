package content

import (
	"context"
	"strings"
	"testing"
)

// TestObjectPastTheCheckWindow pins that the check of an EI reads an object
// that starts more than [veraObjectWindow] bytes past it: the read has moved
// the buffer past the EI, so the stream gives no operation, as it does for an
// object at the end of the window.
func TestObjectPastTheCheckWindow(t *testing.T) {
	for name, gap := range map[string]string{
		"white space": strings.Repeat(" ", veraObjectWindow+100),
		"comment":     " %" + strings.Repeat("c", veraObjectWindow+100) + "\n",
		"window":      strings.Repeat(" ", veraObjectWindow),
	} {
		for _, tail := range []string{"/G gs", "(a) Tj", "<61> Tj", "1 w", "[1] 0 d", "<</A 1>> x"} {
			data := []byte("1 g BI /W 1 /H 1 ID x EI" + gap + tail)
			ops, err := ParseStreamData(context.Background(), data)
			if err != nil || len(ops) != 0 {
				t.Errorf("%s then %q: %d operations and error %v, want none", name, tail, len(ops), err)
			}
			whole, err := ParseStreamData(context.Background(), data, WholeStream())
			if err != nil || len(whole) < 3 {
				t.Errorf("%s then %q: read whole, %d operations and error %v, want the image and what is around it", name, tail, len(whole), err)
			}
		}
	}
}
