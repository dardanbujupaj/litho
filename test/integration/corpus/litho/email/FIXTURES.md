# litho/email corpus fixtures

Self-authored emails, each for a behavior of `pdf.FromEML` or `pdf.FromMSG`. No message of a mailbox is among them: the names, the texts and the pictures are made up for the corpus, the addresses in `example.com`.

- An Internet message is `parts/<name>/message.eml`, its MIME text as it is but for the line ends, which `corpus build` writes as CRLF into `sources/<name>/<name>.eml`.
- An Outlook item, named `msg-*`, is `parts/<name>/message.json`, its properties by name, beside the files it names: bodies, attachments, a directory for an item in it. The build writes the compound file, `sources/<name>/<name>.msg` (`buildMail` in `cmd/corpus/corpus_mail.go`). Rich text is stored uncompressed, a form MS-OXRTFCP allows.

## The reference

No application prints an email as one reference PDF. Its body is HTML, so Chromium judges it: each fixture has a twin, `parts/<name>/twin/`, one HTML page that holds what the PDF should show, and the reference is Chromium's print of the twin (`corpus references`, the pinned Gotenberg image). A twin is written by hand from the source of the message and from what the constructors document, never from a conversion.

What Chromium judges: the layout, the text, the pictures and the links of the body, and where the pages of a long one break.

What it does not judge is litho's own design, which the twin states (`twin.css`, which the build copies into every twin):

- **The look of the block** of the subject and the fields. No other application prints it, and the measures in `twin.css` are the converter's, so the score of its look is circular: it tells a change of the look, not whether the look is right. Its content is not circular: the names, the addresses, the date in the sender's zone, the sizes and the labels of each language are written by hand from the message.
- **The style of a plain text**, its font and its quote bars, circular in the same way; its lines, its quotes and its links are not.
- The page, A4 with margins of 2 cm, the font of a body that names none, and the pages forwarded messages and merged files start on.

`attachments` (`embedded`, `listed`, `merged`) and `locale` are litho's own options: the twin of the fixture shows what they make of it, so no `reference_of` is needed. `attachments-embedded` and `attachments-listed` print the same pages; what the PDF carries is for the unit tests.

`right-to-left` names an expected text (`expectedText`): PDF.js reads the Arabic of Chromium's PDF glyph by glyph, in visual order and in presentation forms. Its subject is one word, as Chromium writes the title of a bookmark of several Arabic words in visual order. `attachments-merged` asks its twin for no outline: the bookmark of a merged file is its name, which no heading of the twin can carry.

A line of text as wide as the page to a tenth of a point may break a word earlier in Chromium, which lays a page out in whole CSS pixels (`text-long`).

## Emails

| Email                  | Exercises                                                                                                                         |
| ---------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| `minimal`              | One line of plain text; the hostile messages are made from it                                                                     |
| `text-plain`           | Line breaks, columns of spaces, a URL that becomes a link                                                                         |
| `text-flowed`          | `format=flowed`: lines joined, quotes in quotes, the signature line                                                               |
| `text-quoted`          | Quotes of two levels between the lines of a reply                                                                                 |
| `text-long`            | Plain text over three pages                                                                                                       |
| `text-right-to-left`   | Hebrew plain text                                                                                                                 |
| `html-only`            | An HTML body without a doctype: quirks mode                                                                                       |
| `alternative`          | `multipart/alternative`: the HTML form prints, the text does not                                                                  |
| `newsletter`           | Tables in tables, 560 pixels wide, centered, on a background, a button                                                            |
| `table-long`           | A table of 90 rows over three pages, its header on each                                                                           |
| `headings-and-links`   | Headings under the subject in the outline, web and mail links, two pages                                                          |
| `style-sheets`         | The style of the message reaches its body and not the block; its `@page` is left out, its `break-before` followed                 |
| `inline-pictures`      | `cid:` pictures in an `img` and in a background, one percent-encoded                                                              |
| `content-location`     | A picture named by its `Content-Location`, relative to the body's; a `data:` one                                                  |
| `text-and-pictures`    | Texts, a picture no body names and an HTML part of a `multipart/mixed`, in order; the picture is listed too                       |
| `charset-windows-1252` | A quoted-printable body and ISO-8859-1 encoded words                                                                              |
| `charset-japanese`     | A Shift_JIS HTML part, an ISO-2022-JP text and subject                                                                            |
| `encoded-headers`      | UTF-8 encoded words, a quoted name with a comma, an RFC 2231 file name in two pieces                                              |
| `fields-missing`       | No sender, no recipient, no date                                                                                                  |
| `body-missing`         | Files and no body                                                                                                                 |
| `recipients-long`      | Thirty recipients: a tall block                                                                                                   |
| `attachments-embedded` | `attachments`: `embedded`, the files listed in the block                                                                          |
| `attachments-listed`   | `attachments`: `listed`: the same pages                                                                                           |
| `attachments-merged`   | `attachments`: `merged`: the pages of an HTML file and of a picture after the message, a file no constructor reads stays attached |
| `forwarded`            | A forwarded message on a page of its own                                                                                          |
| `forwarded-twice`      | A forwarded message in a forwarded message; a sender west of Greenwich                                                            |
| `signed`               | `multipart/signed`: the content prints, the signature does not                                                                    |
| `locale-de`            | `locale` `de-DE`: labels, date and size                                                                                           |
| `locale-fr`            | `locale` `fr-FR`, without a subject                                                                                               |
| `right-to-left`        | An Arabic body, subject and sender                                                                                                |
| `cjk`                  | Chinese, Japanese and Korean; `Content-Language`                                                                                  |
| `paper-a5`             | `paperWidth` and `paperHeight` of A5                                                                                              |
| `msg-html`             | An Outlook item with an HTML body, a copy and a blind copy that is not shown                                                      |
| `msg-rich-text`        | Rich text alone: it prints as plain text                                                                                          |
| `msg-rich-html`        | HTML kept in rich text (MS-OXRTFEX)                                                                                               |
| `msg-inline-picture`   | A `cid:` picture among the attachments                                                                                            |
| `msg-attachments`      | A text body and two files                                                                                                         |
| `msg-forwarded`        | An item in an item; the size listed is that of all the inner item holds                                                           |
| `msg-codepage`         | 8-bit strings and an HTML body in Windows-1251                                                                                    |
| `msg-headers`          | The date in the zone of the transport headers, not in UTC                                                                         |

`attachments-merged` fails the PDF/UA targets on the figure of its merged picture (ISO 14289-1, 7.3), as any undescribed picture does.

## Hostile emails

`corpus build` writes them from code (`cmd/corpus/hostile_mail.go`), the byte-flipped ones from `parts/minimal`; `robustness.json` says how each must end and why: sources that are empty, cut or no message; multiparts without a boundary, with one boundary for all, and nested past the limit; messages forwarded past the limit; floods of parts, recipients and header bytes; words and texts in no encoding they declare; S/MIME and OpenPGP messages, whole and forwarded; resources on the network and in files of the machine; scripts; file names that lead out of a directory; pictures whose headers promise billions of pixels; deep nesting; compound files that are cut or whose chains never end; rich text that expands; noise from a fixed seed.
