// Package cfb reads compound files (MS-CFB), the container of the binary
// Office formats, of encrypted Office documents and of Outlook messages: a
// small file system of storages and streams within one file.
//
// Every sector number is checked against the file and every chain against
// cycles, so a hostile file fails with [office.ErrMalformed], and no walk of
// its directory visits an entry twice.
package cfb
