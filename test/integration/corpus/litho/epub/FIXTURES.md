# litho/epub corpus fixtures

Self-authored EPUB books, each for a behavior of `pdf.FromEPUB`, committed unpacked: `parts/<name>/` holds the entries of the book, which `corpus build` zips into the testdata as `sources/<name>/<name>.epub`, `mimetype` first and stored. The texts, the pictures and the drawings are made up for the corpus. The one file from elsewhere is the repository's Ahem font: `font-embedded` and the twins link `pkg/internal/layout/testdata/Ahem.ttf`, and `font-obfuscated` holds it obfuscated.

## The reference

No application prints a book as one reference PDF. Its chapters are HTML, so Chromium judges them: each fixture has a twin, `parts/<name>/twin/`, one HTML page that holds the chapters in the order they print, and the reference is Chromium's print of the twin (`corpus references`, the pinned Gotenberg image). A twin is written by hand from the content of the book and from what `pdf.FromEPUB` documents, never from a conversion.

What Chromium judges: the layout of each chapter, its text, its pictures and fonts, the pages the chapters start on, the links between them and the outline (`nativeBookmarks` in the twin's `options.json`, whose items are the twin's headings; a title that is no heading in the book is one in the twin, with the look of the book).

What the twin states, and Chromium therefore does not judge but holds litho to:

- The order of the chapters, and which documents print.
- The page: A4 and margins of 2 cm, the defaults of a conversion, and the margin of 8 pixels a browser gives a chapter's body (`twin.css`, which the build copies into every twin).
- The limits on a picture's size, and the pages a cover and a fixed layout take.

A twin is one document where a book is several, so it cannot hold two chapters whose style sheets disagree, nor a fault of litho in resolving a path or a style sheet of the package: the twin shows the result, the book the way there.

`right-to-left` names an expected text (`expectedText`): PDF.js reads the Arabic of Chromium's PDF glyph by glyph, in visual order and in presentation forms. Its file holds the text of the two chapters in reading order, the generated list numbers included.

## Books

| Book                | Exercises                                                                                            |
| ------------------- | ---------------------------------------------------------------------------------------------------- |
| `minimal`           | One chapter and a table of contents; the hostile books are made from it                              |
| `ncx-outline`       | EPUB 2: an NCX of two levels is the outline, its titles no headings of the text                      |
| `nav-outline`       | EPUB 3: a navigation document of two levels, its entries on later pages of long chapters             |
| `headings-outline`  | No table of contents: the headings are the outline                                                   |
| `nav-printed`       | The navigation document in the spine: it prints, its links working                                   |
| `links-across`      | Links to another chapter, to a fragment of one, within a chapter and to the web                      |
| `spine-order`       | A spine in an order that is neither the manifest's nor the file names'                               |
| `spine-aside`       | A document out of the flow (`linear="no"`): it prints last, and links reach it                       |
| `spine-fallback`    | A PDF in the spine whose fallback is a chapter                                                       |
| `container-missing` | No `META-INF/container.xml`: the package document is found by its name                               |
| `cover-picture`     | A cover the package names and no chapter shows: a first page of it                                   |
| `cover-page`        | EPUB 2: a cover document of one picture in an SVG, filling the page once                             |
| `picture-page`      | A document of one tall picture later in the book: 90% of the page's height at most                   |
| `footnotes`         | Notes in the chapter and in a document of notes, with their links back                               |
| `page-rules`        | `@page` of the book: its size is followed, its margins are not; `break-before` and `break-inside`    |
| `fixed-layout`      | Pages of the size their viewport states, positioned content                                          |
| `fixed-mixed`       | One fixed page, wider than tall, between two chapters that flow                                      |
| `svg-chapter`       | An SVG document in the spine                                                                         |
| `images`            | Pictures in a line, in a figure, floating and wider than the page                                    |
| `font-embedded`     | A font of the book, by a path relative to its style sheet                                            |
| `font-obfuscated`   | The same font obfuscated with the book's identifier (IDPF)                                           |
| `style-sheets`      | `xml-stylesheet` instructions, an alternate sheet left out, `@import`, a screen media query left out |
| `typography`        | A drop cap, verse, nested lists, a definition list, a rule and a quote                               |
| `table-long`        | A table of 90 rows over three pages, its header on each                                              |
| `math-switch`       | MathML in a line and in an `epub:switch`, and a switch whose default prints                          |
| `xhtml-syntax`      | XHTML read as XML: elements that close themselves, HTML's named entities, CDATA                      |
| `html-syntax`       | A chapter that is no well-formed XML: read as HTML                                                   |
| `file-names`        | The package document at the root, names with a space, percent-encoded, in another letter case        |
| `right-to-left`     | Arabic and Hebrew chapters                                                                           |
| `cjk`               | Japanese with ruby, simplified Chinese and Korean chapters                                           |
| `paper-a5`          | `paperWidth` and `paperHeight` of A5                                                                 |

## Hostile books

`corpus build` makes them from `parts/minimal` (`cmd/corpus/hostile_book.go`); `robustness.json` says how each must end and why: archives that are empty, cut, flooded, wrongly summed or whose entries are named to land outside the book; deflate bombs in a chapter and in the package document; pictures that share one stream, or whose headers promise billions of pixels; protected books; a spine that names one document 20,000 times, or none that exists; cycles of fallbacks, style sheets and drawings; resources on the network and in files of the machine; scripts; XML entities; deep nesting; a word of 5,000,000 letters; noise from a fixed seed.
