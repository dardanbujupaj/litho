package flatten

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestFlattenCountsSharedFormsOnce pins that the images of the output are
// counted once in each form, however many ways lead to it: eight forms that
// each name the next one twenty times are 20^8 ways to the last.
func TestFlattenCountsSharedFormsOnce(t *testing.T) {
	t.Parallel()
	const forms, uses = 8, 20
	var objs []string
	for i := 1; i <= forms; i++ {
		var names strings.Builder
		for use := range uses {
			fmt.Fprintf(&names, "/F%d %d 0 R ", use, 7+i)
		}
		objs = append(objs, stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency >> /Resources << /XObject << "+names.String()+">> >>", "/F0 Do"))
	}
	objs = append(objs, stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency >>", "0 0 9 9 re f"))
	start := time.Now()
	_, report := flattenBytes(t, fixture{resources: "/XObject << /Fm 7 0 R >>", content: "/Fm Do q /GS1 gs 1 0 0 rg 50 50 20 20 re f Q", objs: objs}.bytes(), Options{})
	if len(report.Pages) != 1 || report.Pages[0].ReplacedImages != 0 {
		t.Errorf("report %+v, want no image replaced", report)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
}
