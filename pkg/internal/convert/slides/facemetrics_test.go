package slides

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// languageFonts returns an index of a Japanese and a Chinese Noto face alone,
// which a style of no installed family matches by its language.
func languageFonts(t testing.TB) *text.Fonts {
	t.Helper()
	dir := t.TempDir()
	for _, region := range []string{"JP", "SC"} {
		face := fontbuild.TrueType{
			PostScriptName: "Face" + region, Family: "Noto Sans CJK " + region, Subfamily: "Regular", NotdefAdvance: 500,
			Glyphs: []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: 500, Empty: true}},
		}.Build()
		if err := os.WriteFile(filepath.Join(dir, region+".ttf"), face, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fonts, err := text.NewFonts(t.Context(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// TestFaceAndMetrics_Language checks that two texts of the same families in
// two languages are each measured by the face of its own.
func TestFaceAndMetrics_Language(t *testing.T) {
	b := &builder{ctx: t.Context(), fonts: languageFonts(t), metrics: map[string]faceEntry{}}
	for _, tc := range []struct{ lang, family string }{{"ja", "Noto Sans CJK JP"}, {"zh-CN", "Noto Sans CJK SC"}} {
		_, fc := b.faceAndMetrics(text.Style{Families: []string{"Missing"}, Lang: tc.lang, Weight: 400, Size: 10})
		if fc == nil || fc.Family() != tc.family {
			t.Errorf("text in %s is measured in %v, want %s", tc.lang, fc, tc.family)
		}
	}
	st := text.Style{Families: []string{"Missing"}, Lang: "ja", Weight: 400, Size: 10}
	if n := testing.AllocsPerRun(100, func() { b.faceAndMetrics(st) }); n > 0 {
		t.Errorf("metrics known already take %v allocations, want none", n)
	}
}
