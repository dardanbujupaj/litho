package odf

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Metadata reads meta.xml's office:meta (ODF 1.3, Part 3, 4): the title,
// who created the document, else who edited it last, as LibreOffice writes
// the PDF's author, the subject, else the description, the keywords, the
// generator and the language; never a date.
//
// # Corpus evidence
//
//   - libreoffice/ods: LibreOffice exports the meta:initial-creator of
//     named-ranges-global.ods, matrix.ods and tdf129940.ods as the PDF's
//     author, not the dc:creator that edited each last.
func (p *Package) Metadata() typeset.Metadata {
	var m typeset.Metadata
	meta := Section(p.Meta, "meta")
	if meta == nil {
		return m
	}
	get := func(space, local string) string {
		return strings.Join(strings.Fields(meta.Child(space, local).TextContent()), " ")
	}
	m.Title = get(NSDC, "title")
	m.Author = get(NSMeta, "initial-creator")
	if m.Author == "" {
		m.Author = get(NSDC, "creator")
	}
	m.Subject = get(NSDC, "subject")
	if m.Subject == "" {
		m.Subject = get(NSDC, "description")
	}
	var kw []string
	for _, k := range meta.All(NSMeta, "keyword") {
		if s := strings.TrimSpace(k.TextContent()); s != "" {
			kw = append(kw, s)
		}
	}
	m.Keywords = strings.Join(kw, ", ")
	m.Creator = get(NSMeta, "generator")
	m.Lang = get(NSDC, "language")
	return m
}
