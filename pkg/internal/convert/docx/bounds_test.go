package docx

import "testing"

// TestFields_HidingNested hides a field's content by the fields around it,
// and shows it again once they end.
func TestFields_HidingNested(t *testing.T) {
	t.Parallel()
	char := func(kind string) string { return `<w:r><w:fldChar w:fldCharType="` + kind + `"/></w:r>` }
	text := func(s string) string { return `<w:r><w:t>` + s + `</w:t></w:r>` }
	instr := func(s string) string { return `<w:r><w:instrText xml:space="preserve">` + s + `</w:instrText></w:r>` }
	body := `<w:p>` + text("a") +
		char("begin") + instr("SET b ") + char("begin") + instr("QUOTE") + char("separate") + text("in the instruction") + char("end") +
		char("separate") + text("hidden") + char("begin") + instr("QUOTE") + char("separate") + text("in the result") + char("end") + char("end") +
		text("b") + char("begin") + instr("QUOTE") + char("separate") + text("c") + char("end") + `</w:p>`
	if got := textOf(build(t, body, nil).root); got != "abc" {
		t.Errorf("text %q, want abc", got)
	}
}
