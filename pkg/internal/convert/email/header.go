package email

import (
	"fmt"
	"html"
	"strings"
	"time"

	mail "github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// blockStyle is the style sheet of the block: the subject over a table of
// one row a field, a rule below. The rule is a box and not a border: a
// border of one side is painted as the difference of two boxes, whose shared
// edges some viewers show as hairlines.
const blockStyle = `
html { font: 9.5pt/1.4 sans-serif; color: #000 }
body { margin: 0 }
div::after { content: ""; display: block; height: 0.75pt; margin-top: 7pt; background: #999 }
h1 { font-size: 15pt; line-height: 1.25; margin: 0 0 7pt; overflow-wrap: anywhere }
table { border-collapse: collapse; width: 100% }
th { font-weight: bold; text-align: start; vertical-align: top; white-space: nowrap; padding: 0 9pt 1.5pt 0; width: 1% }
td { vertical-align: top; padding: 0 0 1.5pt; overflow-wrap: anywhere }
ul { list-style: none; margin: 0; padding: 0 }
`

// block returns the HTML document of the block of m, in the language of loc.
// Every piece of the message in it is text: nothing of it is read as markup,
// linked or loaded.
func block(m *mail.Message, loc models.Locale) string {
	l, lang := words(loc)
	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="%s"><style>%s</style>`, lang, blockStyle)
	fmt.Fprintf(&b, `<div><h1><bdi%s>%s</bdi></h1><table>`, langAttr(m.Lang), html.EscapeString(subject(m, loc)))
	row := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, `<tr><th scope="row">%s</th><td>%s</td></tr>`, html.EscapeString(label), value)
		}
	}
	row(l.from, addresses(m.From))
	row(l.to, addresses(m.To))
	row(l.cc, addresses(m.Cc))
	row(l.date, html.EscapeString(date(m, loc)))
	row(l.attachments, attachments(m, loc))
	b.WriteString("</table></div>")
	return b.String()
}

// langAttr returns a lang attribute, "" for no language.
func langAttr(lang string) string {
	if lang == "" {
		return ""
	}
	return ` lang="` + html.EscapeString(lang) + `"`
}

// subject returns the subject of m, or what stands for an empty one.
func subject(m *mail.Message, loc models.Locale) string {
	if m.Subject != "" {
		return m.Subject
	}
	l, _ := words(loc)
	return l.noSubject
}

// addresses returns a list of mailboxes, each isolated from the direction of
// its neighbours. A name with a comma, which separates the mailboxes, keeps
// the quotes of a message's source (RFC 5322, 3.2.4).
func addresses(list []mail.Address) string {
	var b strings.Builder
	for i, a := range list {
		if i > 0 {
			b.WriteString(", ")
		}
		if strings.Contains(a.Name, ",") {
			a.Name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a.Name) + `"`
		}
		b.WriteString("<bdi>" + html.EscapeString(a.String()) + "</bdi>")
	}
	return b.String()
}

// attachments returns the list of m's files with their sizes.
func attachments(m *mail.Message, loc models.Locale) string {
	if len(m.Attachments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<ul>")
	for _, a := range m.Attachments {
		fmt.Fprintf(&b, "<li><bdi>%s</bdi> (%s)</li>", html.EscapeString(a.Name), html.EscapeString(fileSize(a.Size, loc)))
	}
	b.WriteString("</ul>")
	return b.String()
}

// date returns the date of m as loc writes it, in the zone it was sent
// from, which it names; a date that does not read as the message wrote it.
func date(m *mail.Message, loc models.Locale) string {
	if m.Date.IsZero() {
		return m.RawDate
	}
	const plain = "2006-01-02 15:04 -07:00"
	if m.Date.Year() < 1900 {
		// No date of a number format: a broken clock.
		return m.Date.Format(plain)
	}
	clock := numfmt.CodeTimeHHMM
	if strings.Contains(numfmt.Code(loc, numfmt.CodeTime), "AM/PM") {
		clock = numfmt.CodeTimeHHMMAMPM
	}
	var parts []string
	for _, index := range []int{numfmt.CodeDateNNNNDMMMMYYYY, clock} {
		code := numfmt.Code(loc, index)
		if index == numfmt.CodeTimeHHMMAMPM {
			// A 12-hour clock shows no leading zero in a sentence.
			code = strings.Replace(code, "HH", "H", 1)
		}
		f, err := numfmt.Parse(code)
		if err != nil {
			return m.Date.Format(plain)
		}
		parts = append(parts, strings.TrimSpace(f.WithLocale(loc).Apply(numfmt.Value{Number: serial(m.Date)}).Text))
	}
	s := strings.Join(parts, ", ")
	if m.NoZone {
		return s
	}
	zone := "UTC"
	if _, offset := m.Date.Zone(); offset != 0 {
		zone += m.Date.Format("-07:00")
	}
	return s + " " + zone
}

// serial returns the day number of t's wall clock as numfmt counts days,
// from 30 December 1899.
func serial(t time.Time) float64 {
	wall := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	return wall.Sub(time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC)).Seconds() / (24 * 60 * 60)
}
