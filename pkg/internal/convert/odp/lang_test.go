package odp

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestRead_LanguageOfTheDefaultGraphicStyle locks the language of a
// presentation whose metadata names none: its default graphic style's
// fo:language and fo:country (ODF 1.3, Part 3, 20.204 and 20.211), the
// language the text of every shape takes unless its own style says
// otherwise; the metadata's dc:language when it names one.
//
// # Corpus evidence
//
//   - libreoffice/odp: 74 presentations state a language in their default
//     graphic style and none in their metadata; their conversions left
//     the text their styles do not give a language in none (ISO 14289-1,
//     7.2).
func TestRead_LanguageOfTheDefaultGraphicStyle(t *testing.T) {
	def := `<style:default-style style:family="graphic"><style:text-properties fo:language="pt" fo:country="BR"/></style:default-style>`
	for _, tc := range []struct{ name, styles, meta, want string }{
		{"default graphic style", def, "", "pt-BR"},
		{"the metadata's", def, `<dc:language>en-GB</dc:language>`, "en-GB"},
		{"none", "", "", ""},
	} {
		doc, _ := read(t, flat{styles: tc.styles, meta: tc.meta, body: page("")}.bytes())
		if doc.Meta.Lang != tc.want {
			t.Errorf("%s: language %q, want %q", tc.name, doc.Meta.Lang, tc.want)
		}
	}
}

// TestConvert_DefaultLanguage checks that a presentation that states no
// language takes the one asked for, and that its own wins.
func TestConvert_DefaultLanguage(t *testing.T) {
	def := `<style:default-style style:family="graphic"><style:text-properties fo:language="pt" fo:country="BR"/></style:default-style>`
	box := `<draw:frame svg:x="1cm" svg:y="1cm" svg:width="9cm" svg:height="3cm"><draw:text-box><text:p>a</text:p></draw:text-box></draw:frame>`
	for _, tc := range []struct{ name, styles, want string }{{"none", "", "fr-FR"}, {"its own", def, "pt-BR"}} {
		out, err := Convert(t.Context(), bytes.NewReader(flat{styles: tc.styles, body: page(box)}.bytes()), pinnedFonts(t), office.Options{DefaultLang: "fr-FR"})
		if err != nil {
			t.Fatal(err)
		}
		if out.Metadata.Lang != tc.want {
			t.Errorf("%s: language %q, want %q", tc.name, out.Metadata.Lang, tc.want)
		}
	}
}
