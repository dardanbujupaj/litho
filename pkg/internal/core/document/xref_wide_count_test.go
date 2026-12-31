package document

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestValidateXRefTableFormat_CountPastThirtyTwoBits pins that a subsection
// count whose entries the table cannot hold ends the format scan with no
// violation where int is 32 bits and where it is 64: the count is checked
// before it is multiplied by the 20 bytes of an entry, a product that wraps
// from 107,374,183 entries where int is 32 bits and for the largest 64-bit
// count where it is 64.
func TestValidateXRefTableFormat_CountPastThirtyTwoBits(t *testing.T) {
	t.Parallel()

	for _, count := range []string{"107374183", "3000000000", "9223372036854775807"} {
		t.Run(count, func(t *testing.T) {
			t.Parallel()
			body := "xref\n0 " + count + "\n0000000000 65535 f\r\n0 1\n0000000000 65535 f\r\ntrailer\n<< /Size 1 >>\n"
			if got := (&Document{r: bytes.NewReader([]byte(body)), size: int64(len(body))}).ValidateXRefTableFormat(0); len(got) != 0 {
				t.Errorf("violations = %v, want none", got)
			}
		})
	}
}

// TestValidateXRefTableFormat_LongTable asserts that every subsection header of
// a table is judged, whatever comes before it, and that the violations of a
// table that breaks the format everywhere stay few.
func TestValidateXRefTableFormat_LongTable(t *testing.T) {
	t.Parallel()

	const entry = "0000000000 65535 f\r\n"
	check := func(body string) []error {
		return (&Document{r: strings.NewReader(body), size: int64(len(body))}).ValidateXRefTableFormat(0)
	}
	long := "xref\n0 10000\n" + strings.Repeat(entry, 10000)
	if got := check(long + "10000  1\n" + entry + "trailer\n"); len(got) != 1 {
		t.Errorf("a wide separator after 10000 entries: violations = %v, want one", got)
	}
	if got := check(long + "10000 1\n" + entry + "trailer\n"); len(got) != 0 {
		t.Errorf("a sound table of 10001 entries: violations = %v, want none", got)
	}
	if got := check("xref\n" + strings.Repeat("0  1\n"+entry, 10000) + "trailer\n"); len(got) != limits.MaxViolationsPerRule+1 {
		t.Errorf("10000 wide separators: %d violations, want %d", len(got), limits.MaxViolationsPerRule+1)
	}
}

// TestValidateXRefTableFormat_RowsOfAnotherLength asserts that only a row the
// entries end at is judged as a subsection header: not the digits of a comment
// between the entries, nor a row that short entries before it shift.
func TestValidateXRefTableFormat_RowsOfAnotherLength(t *testing.T) {
	t.Parallel()

	const entry = "0000000000 65535 f\r\n"
	for name, body := range map[string]string{
		"comment": "xref\n0 6\n" + entry + entry + "% " + strings.Repeat("7", 200) + "\n" + strings.Repeat(entry, 4) + "trailer\n",
		"short":   "xref\n0 2\n" + strings.Repeat("0000000000 65535 f\n", 2) + "9 1\n" + entry + "trailer\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := (&Document{r: strings.NewReader(body), size: int64(len(body))}).ValidateXRefTableFormat(0)
			if len(got) != 0 {
				t.Errorf("violations = %v, want none", got)
			}
		})
	}
}
