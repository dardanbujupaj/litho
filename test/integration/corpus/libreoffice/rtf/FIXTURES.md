# libreoffice/rtf corpus fixtures

RTF documents scored by the `diff` feature (see `FEATURES.md`) against Microsoft Word as Office for the web prints them through Microsoft Graph. A selection of LibreOffice's Writer test documents at the commit `LIBREOFFICE_CORE_COMMIT` pins, of which only the list and the hashes are committed. The corpus is provisioned, recorded and drawn as `libreoffice/docx` is (see `corpus/libreoffice/docx/FIXTURES.md`), with the same fonts.

| Path             | What it holds                                                                                                                        |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `documents.json` | The 284 LibreOffice test documents, each by its ID, `<dir>/<file>.rtf` (`rtfexport/fdo30983.rtf`)                                    |
| `files.sha256`   | Every fetched file, `<sha256>  <path in LibreOffice core>`: the 284 documents and `COPYING.MPL`                                      |
| `corpus update`  | `make corpus-update CORPUS=libreoffice/rtf`: selects the documents from a LibreOffice core checkout and writes the two files above   |
| `corpus fetch`   | `make corpus-fetch CORPUS=libreoffice/rtf`: downloads each listed file at the pinned commit into `testdata/libreoffice/rtf/sources/` |

A source's reference is named by its ID with `/` written `__`: `rtfexport__fdo30983.rtf.pdf`.

## How the documents were chosen

`corpus update` keeps a `.rtf` file of at most 150 KiB with a plain ASCII name whose name does not start with `CVE-` or `EDB-`: those hold published attacks, which Word refuses and virus scanners remove. The candidates of each directory are sorted by name and the first ones kept, up to its cap:

| Directory in `sw/qa`                  | ID directory   | Cap |
| ------------------------------------- | -------------- | --- |
| `extras/rtfexport/data`               | `rtfexport`    | 180 |
| `extras/rtfimport/data`               | `rtfimport`    | 70  |
| `extras/layout/data`                  | `layout`       | 20  |
| `core/data/rtf/pass`                  | `core`         | 11  |
| `writerfilter/filters-test/data/pass` | `writerfilter` | 3   |

LibreOffice's test documents are under the Mozilla Public License 2.0: they are downloaded for testing and never committed or redistributed.

## Refused by Microsoft

7 of the 284 have no reference and are not scored: Word for the web answers that it does not support the file. Six are `layout` documents cut down from crash reports (`LIBREOFFICE-*`, `forcepoint90`, `forcepoint93-2`, `forcepoint102`, `forcepoint-swfootnoteframe-1`), one an embedded object without a picture (`rtfimport/ole-inline.rtf`).
