package compliance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// deepLevels is how many objects a deep tree of these tests chains, far past
// any depth a recursive walk could reach. The race detector makes each cost
// several times more, so its runs chain fewer.
func deepLevels() int {
	if raceEnabled {
		return 3000
	}
	return 100_000
}

// deepTree is a document whose tree is one long chain. In every part, kids
// stands for the next object of the chain, or two references to it, next for
// one, parent for the object above and bottom for the first of last,
// after for the second.
type deepTree struct {
	catalog, page string
	// head is object 4, naming object 5, the top of the chain, node is a link
	// of it, and last holds the objects at its end.
	head, node string
	last       []string
}

func (d deepTree) build(levels int, doubled bool) []byte {
	bottom := 5 + levels
	at := func(num int, body string) string {
		next := fmt.Sprintf("%d 0 R", num+1)
		kids := next
		if doubled {
			kids = next + " " + next
		}
		return strings.NewReplacer("kids", kids, "next", next, "parent", fmt.Sprintf("%d 0 R", num-1), "bottom", fmt.Sprintf("%d 0 R", bottom), "after", fmt.Sprintf("%d 0 R", bottom+1)).Replace(body)
	}
	objs := []string{
		at(1, "<< /Type /Catalog /Pages 2 0 R "+d.catalog+" >>"),
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		at(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] "+d.page+" >>"),
		at(4, d.head),
	}
	for num := 5; num < bottom; num++ {
		objs = append(objs, at(num, d.node))
	}
	for i, obj := range d.last {
		objs = append(objs, at(bottom+i, obj))
	}
	return cyclePDF(objs...)
}

// judge validates data against profile and returns the rules it fails, sorted,
// and what the run says it did not check.
func judge(t *testing.T, data []byte, profile string) ([]string, []models.Unchecked) {
	t.Helper()
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	ctx, cancel := context.WithTimeout(context.Background(), testlimit.Duration(60*time.Second))
	defer cancel()
	ctx, entries := WithUncheckedLedger(ctx)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	var errs []error
	if strings.HasPrefix(profile, "PDF/UA") {
		errs, err = ValidatePDFUA(ctx, doc, models.PDFUAProfile(profile))
	} else {
		errs, err = ValidatePDFA(ctx, doc, models.PDFAProfile(profile))
	}
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	rules := make(map[string]bool)
	for _, e := range errs {
		var v Violation
		if errors.As(e, &v) {
			rules[fmt.Sprintf("%s %s t%d", v.Rule.Specification, v.Rule.Clause, v.Rule.TestNumber)] = true
		}
	}
	return slices.Sorted(maps.Keys(rules)), entries()
}

// whats joins what the entries say was not checked.
func whats(entries []models.Unchecked) string {
	var out []string
	for _, u := range entries {
		out = append(out, u.What)
	}
	return strings.Join(out, "; ")
}

// TestDeepTreesAreJudgedWhole pins that a tree of a document is judged to its
// end: whatever its depth, and whether each object names the next one once or
// twice, the document fails the rules the same tree fails when it is four
// levels deep, no fewer for a fault at its end and no more for what its end
// states. Where a limit cut a reading short, the run says so.
func TestDeepTreesAreJudgedWhole(t *testing.T) {
	t.Parallel()
	const js = "<< /S /JavaScript /JS (x) >>"
	const mark = "/MarkInfo << /Marked true >> /Lang (en) /StructTreeRoot 4 0 R"
	const head = "<< /Type /StructTreeRoot /K 5 0 R /ParentTree << /Nums [] >> >>"
	structTree := func(last ...string) deepTree {
		return deepTree{catalog: mark, head: head, node: "<< /Type /StructElem /S /Sect /P parent /K [kids] >>", last: last}
	}
	fields := func(last string) deepTree {
		return deepTree{catalog: "/AcroForm << /Fields [4 0 R] >>", head: "<< /T (a) /Kids [5 0 R] >>", node: "<< /T (a) /Parent parent /Kids [kids] >>", last: []string{last}}
	}
	outline := func(last string) deepTree {
		return deepTree{catalog: "/Outlines 4 0 R", head: "<< /First 5 0 R >>", node: "<< /Title (a) /First next >>", last: []string{last}}
	}
	tests := []struct {
		name    string
		tree    deepTree
		profile string
		// fails is a rule the end of the tree fails, "" when it is sound.
		fails string
		// unchecked is what a run past every limit says it left out.
		unchecked string
	}{
		{"figure", structTree("<< /Type /StructElem /S /Figure /P parent >>"), "PDF/UA-1", "ISO_14289_1 7.3 t1", ""},
		{"element type", structTree("<< /Type /StructElem /S /Foo /P parent >>"), "PDF/UA-1", "ISO_14289_1 7.1 t5", ""},
		{"element type in a namespace", structTree("<< /Type /StructElem /S /Foo /P parent >>"), "PDF/UA-2", "ISO_14289_2 8.2.4 t1", ""},
		{"element language", structTree("<< /Type /StructElem /S /P /P parent /Lang (a b!) >>"), "PDF/UA-1", "ISO_14289_1 7.2 t29", ""},
		{"element identifier", structTree("<< /Type /StructElem /S /Note /P parent >>"), "PDF/UA-1", "ISO_14289_1 7.9 t1", ""},
		{"grouping elements", deepTree{catalog: mark, head: head, node: "<< /Type /StructElem /S /Div /P parent /K [kids] >>", last: []string{"<< /Type /StructElem /S /TR /P parent >>"}}, "PDF/UA-2", "ISO_32005 Table 5. StructTreeRoot-TR t1", "Div, Part and NonStruct structure elements nested more than 32 levels deep not checked past 262144 steps"},
		{"outline action", outline("<< /Title (b) /A " + js + " >>"), "PDF/A-2b", "ISO_19005_2 6.5.1 t1", ""},
		{"outline destination", outline("<< /Title (b) /A << /S /GoTo /D [3 0 R /Fit] >> >>"), "PDF/UA-2", "ISO_14289_2 8.8 t2", ""},
		{"chained action", deepTree{catalog: "/OpenAction 4 0 R", head: "<< /S /Named /N /NextPage /Next 5 0 R >>", node: "<< /S /Named /N /NextPage /Next [kids] >>", last: []string{js}}, "PDF/A-2b", "ISO_19005_2 6.5.1 t1", ""},
		{"field action", fields("<< /T (z) /FT /Tx /AA << /K " + js + " >> >>"), "PDF/A-2b", "ISO_19005_2 6.4.1 t2", ""},
		{"field tooltip", fields("<< /T (z) /FT /Tx /TU (a) >>"), "PDF/UA-1", "ISO_14289_1 7.2 t25", ""},
		{"rich text field", fields("<< /T (z) /FT /Tx /RV (<body>a</body>) >>"), "PDF/UA-2", "ISO_14289_2 8.10.3.3 t1", ""},
		{"order of the layers", deepTree{catalog: "/OCProperties << /OCGs [bottom after] /D << /Name (D) /Order 4 0 R >> >>", head: "[5 0 R]", node: "[kids]", last: []string{"<< /Type /OCG /Name (L) >>", "<< /Type /OCG /Name (M) >>"}}, "PDF/A-2b", "ISO_19005_2 6.9 t3", ""},
		{"parent tree", deepTree{
			catalog: "/MarkInfo << /Marked true >> /Lang (en) /StructTreeRoot << /Type /StructTreeRoot /ParentTree 4 0 R /K << /Type /StructElem /S /Link /K << /Type /OBJR /Obj bottom >> >> >>",
			page:    "/Tabs /S /Annots [<< /Type /Annot /Subtype /Link /Contents (a) /Rect [0 0 9 9] /StructParent 0 >>]",
			head:    "<< /Kids [5 0 R] >>", node: "<< /Kids [kids] >>",
			last: []string{"<< /Nums [0 next] >>", "<< /Type /StructElem /S /Link >>"},
		}, "PDF/UA-1", "", ""},
		{"halftone", deepTree{page: "/Resources << /ExtGState << /G << /HT 4 0 R >> >> >> /Contents after", head: "<< /HalftoneType 5 /Default 5 0 R /Cyan next >>", node: "<< /HalftoneType 5 /Default next /Cyan next >>", last: []string{"<< /HalftoneType 6 /HalftoneName (a) >>", "<< /Length 5 >>\nstream\n/G gs\nendstream"}}, "PDF/A-2b", "ISO_19005_2 6.2.5 t4", ""},
		{"function", deepTree{
			page: "/Resources << /ColorSpace << /C [/Separation /X /DeviceGray 4 0 R] >> >> /Contents after",
			head: "<< /FunctionType 3 /Domain [0 1] /Functions [5 0 R] /Bounds [] /Encode [0 1] >>",
			node: "<< /FunctionType 3 /Domain [0 1] /Functions [kids] /Bounds [] /Encode [0 1] >>",
			last: []string{"<< /FunctionType 4 /Domain [0 1] /Range [0 1] /Length 17 >>\nstream\n{ pop 40000.5 0 }\nendstream", "<< /Length 11 >>\nstream\n/C cs 1 scn\nendstream"},
		}, "PDF/A-1b", "ISO_19005_1 6.1.12 t2", ""},
	}
	for _, tt := range tests {
		for _, doubled := range []bool{false, true} {
			name, levels := tt.name, deepLevels()
			if strings.HasPrefix(tt.name, "element") || tt.unchecked != "" {
				levels /= 10 // The figure's tree again.
			}
			if doubled {
				// Read once per path, 2^levels.
				name, levels = tt.name+", doubled", 300
			}
			t.Run(name, func(t *testing.T) {
				shallow, _ := judge(t, tt.tree.build(4, doubled), tt.profile)
				if tt.fails != "" && !slices.Contains(shallow, tt.fails) {
					t.Fatalf("four levels fail %q, want %q", shallow, tt.fails)
				}
				deep, unchecked := judge(t, tt.tree.build(levels, doubled), tt.profile)
				if !slices.Equal(deep, shallow) {
					t.Errorf("%d levels fail %q, four fail %q", levels, deep, shallow)
				}
				// The race detector's run is within the limit, too.
				if doubled || raceEnabled {
					tt.unchecked = ""
				}
				if got := whats(unchecked); got != tt.unchecked {
					t.Errorf("unchecked %q, want %q", got, tt.unchecked)
				}
			})
		}
	}
}

// TestDirectNestingIsJudgedWhole pins the walks of one object's direct values:
// the metadata stream named 5,000 arrays deep is judged, and a role map of
// 20,000 names, each mapped to the next and the last to P, leads the type of
// each element to a standard one, in one reading of the map.
func TestDirectNestingIsJudgedWhole(t *testing.T) {
	t.Parallel()
	nested := func(levels int) []byte {
		return deepTree{
			catalog: "/X " + strings.Repeat("[", levels) + "<< /Metadata 4 0 R >>" + strings.Repeat("]", levels),
			head:    "<< /Type /Metadata /Subtype /XML /Length 6 >>\nstream\n<a><b>\nendstream",
			last:    []string{"null"},
		}.build(0, false)
	}
	shallow, _ := judge(t, nested(1), "PDF/A-2b")
	sound, _ := judge(t, []byte(strings.Replace(string(nested(1)), "/Metadata 4 0 R", "/Metadaty 4 0 R", 1)), "PDF/A-2b")
	if slices.Equal(shallow, sound) {
		t.Fatalf("the metadata stream fails nothing: %q", shallow)
	}
	if deep, unchecked := judge(t, nested(5000), "PDF/A-2b"); !slices.Equal(deep, shallow) || len(unchecked) > 0 {
		t.Errorf("5,000 levels fail %q, one fails %q; unchecked %+v", deep, shallow, unchecked)
	}

	mapped := func(names int) []byte {
		var roleMap, kids strings.Builder
		for i := range names {
			fmt.Fprintf(&roleMap, "/A%d /A%d ", i, i+1)
			fmt.Fprintf(&kids, "<< /Type /StructElem /S /A%d >> ", i)
		}
		fmt.Fprintf(&roleMap, "/A%d /P", names)
		return deepTree{
			catalog: "/MarkInfo << /Marked true >> /Lang (en) /StructTreeRoot 4 0 R",
			head:    "<< /Type /StructTreeRoot /K [" + kids.String() + "] /RoleMap << " + roleMap.String() + " >> >>",
			last:    []string{"null"},
		}.build(0, false)
	}
	short, _ := judge(t, mapped(2), "PDF/UA-1")
	if long, unchecked := judge(t, mapped(20_000), "PDF/UA-1"); !slices.Equal(long, short) || len(unchecked) > 0 {
		t.Errorf("a chain of 20,000 names fails %q, of two %q; unchecked %+v", long, short, unchecked)
	}
}
