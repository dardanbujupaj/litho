# govdocs corpus fixtures

Govdocs1 is a corpus of a million files Digital Corpora gathered from United States government web sites, redistributed in thread archives of about a thousand files each. Its corpora sample the threads `GOVDOCS_THREADS` in `corpus/versions.env` pins, and `govdocs/rtf` all of them, which `GOVDOCS_RTF_THREADS` names, as five threads hold too few RTF files:

| Corpus        | Fixtures                                | Scored against                                                        |
| ------------- | --------------------------------------- | --------------------------------------------------------------------- |
| `govdocs/pdf` | Every PDF of the threads, about 1,100   | PDF.js, veraPDF and the other PDF oracles; downloaded in the image    |
| `govdocs/doc` | 100 Word 97 to 2003 documents           | Microsoft, by the `diff` feature                                      |
| `govdocs/rtf` | 100 RTF documents                       | Microsoft, by the `diff` feature; 1 Word gives no answer on has none  |
| `govdocs/xls` | 100 Excel 97 to 2003 workbooks          | Microsoft, by the `diff` feature; 5 over Excel's page limit have none |
| `govdocs/ppt` | 100 PowerPoint 97 to 2003 presentations | Microsoft, by the `diff` feature; 2 PowerPoint fails on have none     |

The pinned threads hold no OOXML document: these are the real documents the older formats were used for, where the poi and libreoffice corpora hold test cases. litho reads none of the binary formats: `govdocs/doc`, `govdocs/xls` and `govdocs/ppt` score a convert error on every document.

The Office corpora work as the libreoffice OOXML corpora do, against Office for the web through Microsoft Graph. A binary workbook cannot be given a Letter `pageSetup` as an OOXML one is, so a sheet without one prints on the paper of the account's region. Only the lists and the hashes are committed: `make corpus-fetch CORPUS=govdocs` downloads the documents and `make corpus-references CORPUS=govdocs` builds their references in the testdata; `make corpus-prepare CORPUS=govdocs` runs both, then the goldens.

| Path                      | What it holds                                                                                                                       |
| ------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| `<format>/documents.json` | The documents, each `{"id", "path"}`: the ID `<thread>/<file>`, the path `<thread>.zip/<entry>`                                     |
| `<format>/files.sha256`   | `<sha256>  <path>` for each document                                                                                                |
| `<format>/manifest.json`  | The corpus manifest; `references.source_pin` names `GOVDOCS_THREADS`, `GOVDOCS_RTF_THREADS` for RTF                                 |
| `corpus update`           | `make corpus-update CORPUS=govdocs/<format>`: rewrites the two lists above, reading the thread archives through HTTP range requests |
| `corpus fetch`            | `make corpus-fetch CORPUS=govdocs`: reads the listed entries out of the thread archives with HTTP range requests, hash-checked      |

## How the documents were chosen

`corpus update` lists the archives' files of the format's extension of at most 2 MiB (real documents run larger than test cases: the threads' presentations average 3 MB) and takes them in the order of the SHA-256 of their path, so the choice stays put when the caps change. It downloads each, and keeps it when it qualifies as `corpus update` (`cmd/corpus/select_qualify.go`) decides (see `poi/FIXTURES.md`), until 100 are kept: Word 6 and 95 documents, BIFF5 workbooks, encrypted files and files with macros or embedded objects are passed over.

The documents of `govdocs/rtf` were drawn at random, once, from the 1,025 `.rtf` files of the thousand threads, at any size: Word, WordPad and report generators wrote them. `corpus update` does not draw them again. 1 of the 100, `010/010383.rtf`, a report of 4,169 pages, has no reference: Word for the web does not answer in the time it gives a conversion.
