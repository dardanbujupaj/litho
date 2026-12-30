package cmap

import (
	"fmt"
	"strings"
	"testing"
)

// TestRetainedBytes_CountsEveryTable checks that the estimate covers the text
// and the string headers of a CMap that maps every two-byte code, and that the
// strict view a non-conforming range makes the CMap keep is counted beside the
// mapping.
func TestRetainedBytes_CountsEveryTable(t *testing.T) {
	t.Parallel()

	const codes = 1 << 16
	var program strings.Builder
	program.WriteString("256 beginbfrange\n")
	for high := range 256 {
		fmt.Fprintf(&program, "<%02X00> <%02XFF> <0041>\n", high, high)
	}
	retained := func(source string) int64 {
		t.Helper()
		c, err := Parse(t.Context(), []byte(source))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(c.Mapping) != codes {
			t.Fatalf("mapping holds %d codes, want %d", len(c.Mapping), codes)
		}
		return c.RetainedBytes()
	}

	one := retained(program.String() + "endbfrange\n")
	// Two string headers and two bytes of code for each entry.
	if floor := int64(codes * (32 + 2)); one < floor {
		t.Errorf("RetainedBytes() = %d for %d codes, want at least %d", one, codes, floor)
	}
	two := retained(program.String() + "<10FE> <1101> <0041>\nendbfrange\n")
	if two < one*3/2 {
		t.Errorf("RetainedBytes() = %d with a strict view, want about twice the %d without", two, one)
	}
	t.Logf("%d bytes for one table, %d for two", one, two)
}
