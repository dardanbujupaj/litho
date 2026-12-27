package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io/fs"
	"math/rand/v2"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/pdf"
)

// The emails and the books `corpus cost` measures: a report as the body of a
// message, messages of large attachments in EML and MSG, a message merged with
// its attachments, and the report as an EPUB book of chapters.

// costMailOptions is what a measurement email or book is converted with, the
// options.json beside it.
type costMailOptions struct {
	// Merged merges the email with its attachments
	// ([models.EmailAttachmentsMerged]).
	Merged bool `json:"merged,omitempty"`
	// PageCount shows the page and the page count in a footer.
	PageCount bool `json:"pageCount,omitempty"`
}

// readCostMailOptions reads the options.json of dir, none when it has none.
func readCostMailOptions(dir string) (costMailOptions, error) {
	var o costMailOptions
	data, err := os.ReadFile(filepath.Join(dir, "options.json")) //nolint:gosec // a measurement input
	if errors.Is(err, fs.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	return o, json.Unmarshal(data, &o)
}

// footer returns the option of the footer o asks for, nil for none.
func (o costMailOptions) footer() pdf.WebOption {
	if !o.PageCount {
		return nil
	}
	return pdf.WithFooter(models.PageBand{HTML: "<p>", CSS: `p { text-align: center; font-size: 9pt } p::after { content: counter(page) " of " counter(pages) }`})
}

// costFile is a file a measurement email carries.
type costFile struct {
	name, mimeType string
	// id is the Content-ID the body shows an inline picture by, "" for an
	// attachment.
	id   string
	data []byte
}

// costPhoto returns a JPEG photograph of 800 by 600 pixels.
func costPhoto() ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	stressPhoto(img, 1)
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 85})
	return b.Bytes(), err
}

// costMailBody returns the report of n sections as the HTML body of a message,
// the picture photo before it.
func costMailBody(n int) string {
	return strings.Replace(string(costReportHTML(n)), "<body>", `<body><p><img src="cid:photo" width="400"></p>`, 1)
}

// costReportFiles returns the picture and the attachments of a message: the
// report in DOCX, the sales workbook, a CSV and an HTML page, all small.
func costReportFiles() ([]costFile, error) {
	photo, err := costPhoto()
	if err != nil {
		return nil, err
	}
	doc, err := costReportDocx(costReportSections[0], false)
	if err != nil {
		return nil, err
	}
	book, err := costSalesXlsx(costSalesSheets[0], costSalesRows[0])
	if err != nil {
		return nil, err
	}
	return []costFile{
		{name: "photo.jpg", mimeType: "image/jpeg", id: "photo", data: photo},
		{name: "report.docx", mimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", data: doc},
		{name: "sales.xlsx", mimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data: book},
		{name: "sales.csv", mimeType: "text/csv", data: stressCSV(5000)},
		{name: "notes.html", mimeType: "text/html", data: costReportHTML(costReportSections[0])},
	}, nil
}

// costLargeFiles returns the picture of a message and 32 MiB of attachments:
// 24 of bytes that do not compress, as an archive's, and 8 of text.
func costLargeFiles() ([]costFile, error) {
	photo, err := costPhoto()
	if err != nil {
		return nil, err
	}
	r := rand.New(rand.NewPCG(21, 22)) //nolint:gosec // a fixed seed, for the same bytes each build
	noise := make([]byte, 24<<20)
	for i := 0; i < len(noise); i += 8 {
		binary.LittleEndian.PutUint64(noise[i:], r.Uint64())
	}
	return []costFile{
		{name: "photo.jpg", mimeType: "image/jpeg", id: "photo", data: photo},
		{name: "files.zip", mimeType: "application/zip", data: noise},
		{name: "log.txt", mimeType: "text/plain", data: stressText(8 << 20)},
	}, nil
}

// costMailDate is the date a measurement email was sent.
const costMailDate = "Mon, 6 Jan 2025 09:30:00 +0000"

// costEML returns the message of body and files in the Internet message format
// (RFC 5322, RFC 2045).
func costEML(body string, files []costFile) []byte {
	const boundary = "cost-boundary"
	var b bytes.Buffer
	b.WriteString("From: Ada Marsh <ada@example.com>\r\nTo: Ben Ito <ben@example.com>, team@example.com\r\nSubject: Quarterly report\r\nDate: " + costMailDate +
		"\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=" + boundary + "\r\n")
	part := func(header string, data []byte) {
		b.WriteString("\r\n--" + boundary + "\r\n" + header + "Content-Transfer-Encoding: base64\r\n\r\n")
		text := base64.StdEncoding.EncodeToString(data)
		for len(text) > 76 {
			b.WriteString(text[:76] + "\r\n")
			text = text[76:]
		}
		b.WriteString(text)
	}
	part("Content-Type: text/html; charset=utf-8\r\n", []byte(body))
	for _, f := range files {
		disposition := "attachment"
		id := ""
		if f.id != "" {
			disposition, id = "inline", "Content-ID: <"+f.id+">\r\n"
		}
		part("Content-Type: "+f.mimeType+"\r\nContent-Disposition: "+mime.FormatMediaType(disposition, map[string]string{"filename": f.name})+"\r\n"+id, f.data)
	}
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.Bytes()
}

// costMSG returns the message of body and files as Outlook saves it
// (MS-OXMSG): a compound file of a stream a property.
func costMSG(body string, files []costFile) ([]byte, error) {
	text := func(id, s string) cfbtest.Entry {
		var data []byte
		for _, u := range utf16.Encode([]rune(s)) {
			data = binary.LittleEndian.AppendUint16(data, u)
		}
		return cfbtest.Entry{Name: "__substg1.0_" + id + "001F", Data: data}
	}
	entries := make([]cfbtest.Entry, 0, 6+len(files))
	entries = append(entries,
		// The header of the property stream, and no property (2.4.1.1).
		cfbtest.Entry{Name: "__properties_version1.0", Data: make([]byte, 32)},
		text("001A", "IPM.Note"),
		text("0037", "Quarterly report"),
		text("0042", "Ada Marsh"),
		text("5D02", "ada@example.com"),
		cfbtest.Entry{Name: "__substg1.0_10130102", Data: []byte(body)},
	)
	for i, f := range files {
		attached := []cfbtest.Entry{
			{Name: "__properties_version1.0", Data: make([]byte, 8)},
			text("3707", f.name),
			text("370E", f.mimeType),
			{Name: "__substg1.0_37010102", Data: f.data},
		}
		if f.id != "" {
			attached = append(attached, text("3712", f.id))
		}
		entries = append(entries, cfbtest.Entry{Name: fmt.Sprintf("__attach_version1.0_#%08X", i), Entries: attached})
	}
	return cfbtest.File(4, entries)
}

// costChapterSections is how many sections of the report a chapter of the
// measurement book holds.
const costChapterSections = 5

// costBookEPUB returns the report of n sections as an EPUB book: a chapter
// every [costChapterSections], a style sheet they share, a table of contents,
// and a photograph a chapter.
func costBookEPUB(n int) ([]byte, error) {
	photo, err := costPhoto()
	if err != nil {
		return nil, err
	}
	page := string(costReportHTML(n))
	css := page[strings.Index(page, "<style>")+len("<style>") : strings.Index(page, "</style>")]
	body := page[strings.Index(page, "<h2"):strings.Index(page, "</body>")]
	sections := strings.SplitAfter(strings.ReplaceAll(body, "<h2", "\x00<h2"), "\x00")
	for i := range sections {
		sections[i] = strings.TrimSuffix(sections[i], "\x00")
	}
	sections = sections[1:]
	xhtml := func(content string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" lang="en"><head><title>Quarterly report</title><link rel="stylesheet" href="book.css"/></head><body>` + content + `</body></html>`)
	}
	parts := map[string][]byte{
		"META-INF/container.xml": []byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"OPS/book.css":           []byte(css),
		"OPS/photo.jpg":          photo,
	}
	var items, spine, toc strings.Builder
	for i := 0; i*costChapterSections < len(sections); i++ {
		name := fmt.Sprintf("chapter-%03d.xhtml", i+1)
		chapter := strings.Join(sections[i*costChapterSections:min((i+1)*costChapterSections, len(sections))], "")
		parts["OPS/"+name] = xhtml(fmt.Sprintf(`<h1>Chapter %d</h1><p><img src="photo.jpg" alt="A photograph"/></p>`, i+1) + chapter)
		fmt.Fprintf(&items, `<item id="c%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i+1)
		fmt.Fprintf(&toc, `<li><a href="%s">Chapter %d</a></li>`, name, i+1)
	}
	parts["OPS/nav.xhtml"] = xhtml(`<nav epub:type="toc"><ol>` + toc.String() + `</ol></nav>`)
	parts["OPS/book.opf"] = []byte(`<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">cost</dc:identifier><dc:title>Quarterly report</dc:title><dc:language>en</dc:language></metadata><manifest>` +
		`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="css" href="book.css" media-type="text/css"/><item id="photo" href="photo.jpg" media-type="image/jpeg"/>` + items.String() + `</manifest><spine>` + spine.String() + `</spine></package>`)
	return zipPackage(parts)
}
