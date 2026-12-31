package docx

import (
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// TestRevisions_DeletedMath reads the revision mark a math run holds beside
// its text, and the one of an object's control character: the view that
// drops the text drops the run, and the object once it holds no run.
func TestRevisions_DeletedMath(t *testing.T) {
	t.Parallel()
	run := func(props, text string) string {
		return `<m:r>` + props + `<m:t>` + text + `</m:t></m:r>`
	}
	mark := func(kind string) string {
		return `<w:` + kind + ` w:id="1" w:author="Ada"><w:rPr><w:rFonts w:ascii="Cambria Math"/></w:rPr></w:` + kind + `>`
	}
	fraction := func(ctrl, num, den string) string {
		return `<m:f><m:fPr><m:ctrlPr>` + ctrl + `</m:ctrlPr></m:fPr><m:num>` + num + `</m:num><m:den>` + den + `</m:den></m:f>`
	}
	del, ins := mark("del"), mark("ins")
	for _, tc := range []struct {
		name, math string
		// want is the equation's description in each view, "" for none.
		want [3]string
	}{
		{"deleted run", run("", "a") + run(del, "b"), [3]string{"𝑎", "𝑎 𝑏", "𝑎 𝑏"}},
		{"inserted run", run("", "a") + run(ins, "b"), [3]string{"𝑎 𝑏", "𝑎", "𝑎 𝑏"}},
		{"deleted equation", run(del, "a"), [3]string{"", "𝑎", "𝑎"}},
		{"deleted fraction", run("", "a") + fraction(del, run(del, "b"), run(del, "c")), [3]string{"𝑎", "𝑎 𝑏 𝑐", "𝑎 𝑏 𝑐"}},
		{"fraction whose mark alone is deleted", fraction(del, run("", "b"), run("", "c")), [3]string{"𝑏 𝑐", "𝑏 𝑐", "𝑏 𝑐"}},
	} {
		for i, view := range views {
			b := buildWith(t, `<w:p><m:oMath>`+tc.math+`</m:oMath></w:p>`, nil, office.Options{TrackedChanges: view})
			got := ""
			for _, n := range role(b.root, "Formula") {
				got += n.Alt
			}
			if got != tc.want[i] {
				t.Errorf("%s, view %d: equation %q, want %q", tc.name, view, got, tc.want[i])
			}
		}
	}
}

// TestRevisions_LongMove pairs a deletion with an insertion of its text
// however long the text is.
func TestRevisions_LongMove(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("a moved sentence ", 1<<10)
	el := func(local string, kids ...*ooxml.Element) *ooxml.Element {
		return &ooxml.Element{Space: w, Local: local, Children: kids}
	}
	revision := func(local, textLocal, text string) *ooxml.Element {
		t := el(textLocal)
		t.Text = text
		return el(local, el("r", t))
	}
	del, ins := revision("del", "delText", text), revision("ins", "t", text)
	other := revision("ins", "t", text+"changed")
	r := &revisions{moved: map[*ooxml.Element]bool{}}
	r.findMoves(el("body", el("p", del), el("p", ins), el("p", other)))
	if !r.moved[del] || !r.moved[ins] || r.moved[other] {
		t.Errorf("moved: deletion %v, insertion %v, other insertion %v, want true, true, false", r.moved[del], r.moved[ins], r.moved[other])
	}
}

// TestMergeDeleted_ManyMarks joins many paragraphs in one list: what it
// allocates follows them, not their square.
func TestMergeDeleted_ManyMarks(t *testing.T) {
	const n = 20000
	run := &ooxml.Element{Space: w, Local: "r"}
	mark := &ooxml.Element{Space: w, Local: "pPr", Children: []*ooxml.Element{{Space: w, Local: "rPr", Children: []*ooxml.Element{{Space: w, Local: "del"}}}}}
	kids := make([]*ooxml.Element, 0, n+1)
	for range n {
		kids = append(kids, &ooxml.Element{Space: w, Local: "p", Children: []*ooxml.Element{mark, run}})
	}
	kids = append(kids, &ooxml.Element{Space: w, Local: "p", Children: []*ooxml.Element{run}})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out := mergeDeleted(kids)
	runtime.ReadMemStats(&after)
	if len(out) != 1 || len(out[0].Children) != n+1 {
		t.Fatalf("%d paragraphs, the first of %d children, want one of %d", len(out), len(out[0].Children), n+1)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("joining %d paragraphs allocates %d bytes, want at most 16 MiB", n, got)
	}
}
