package main

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// Counts of the RTF stress documents: far past what a real document holds,
// short of what the input cap refuses outright.
const (
	rtfGroupDepth   = 5_000_000
	rtfNestedTables = 100_000
	rtfRowCells     = 100_000
	rtfLists        = 130_000
	rtfStyles       = 10_000
	rtfDrawings     = 50_000
	rtfFrames       = 20_000
	rtfFields       = 200_000
	rtfPictures     = 20_000
	rtfNotes        = 20_000
)

// rtfStressDocs returns the RTF documents of the stress corpus.
func rtfStressDocs() []stressDoc {
	doc := func(name string, content func() string) stressDoc {
		return stressDoc{"rtf-" + name, "index.rtf", writeStressFile("index.rtf", func() string {
			return `{\rtf1\ansi ` + hostileMarker + `\par ` + content()
		})}
	}
	return []stressDoc{
		doc("deep-groups", func() string { return strings.Repeat(`{`, rtfGroupDepth) + "in" }),
		doc("nested-tables", func() string {
			var b strings.Builder
			for i := range rtfNestedTables {
				fmt.Fprintf(&b, `\pard\intbl\itap%d a`, i+1)
			}
			for range rtfNestedTables {
				b.WriteString(`\nestcell{\*\nesttableprops\trowd\cellx500\nestrow}`)
			}
			return b.String() + `\cell\trowd\cellx9000\row}`
		}),
		doc("row-cells", func() string {
			var b strings.Builder
			b.WriteString(`\trowd`)
			for i := range rtfRowCells {
				fmt.Fprintf(&b, `\clvmgf\cellx%d`, i)
			}
			return b.String() + `\intbl` + strings.Repeat(`\cell`, rtfRowCells) + `\row}`
		}),
		doc("lists", func() string {
			var list, override, body strings.Builder
			for i := range rtfLists {
				fmt.Fprintf(&list, `{\list{\listlevel\levelnfc0{\leveltext\'02\'00.;}{\levelnumbers\'01;}}\listid%d}`, i+1)
				fmt.Fprintf(&override, `{\listoverride\listid%d\ls%d}`, i+1, i+1)
			}
			for i := range 100 {
				fmt.Fprintf(&body, `\pard\ls%d item\par`, i*1000+1)
			}
			return `{\*\listtable` + list.String() + `}{\*\listoverridetable` + override.String() + `}` + body.String() + `}`
		}),
		doc("style-chain", func() string {
			var b strings.Builder
			for i := range rtfStyles {
				fmt.Fprintf(&b, `{\s%d\sbasedon%d\b S%d;}`, i+1, (i+1)%rtfStyles+1, i)
			}
			return `{\stylesheet` + b.String() + `}\s1 a\par}`
		}),
		doc("drawings", func() string {
			return strings.Repeat(`{\shp{\*\shpinst\shpleft0\shptop0\shpright900\shpbottom900{\sp{\sn shapeType}{\sv 1}}{\sp{\sn rotation}{\sv 2147483647}}{\sp{\sn pVertices}{\sv 8;999999999;(1,1)}}}}`, rtfDrawings) + `a\par}`
		}),
		doc("frames", func() string {
			return strings.Repeat(`\pard\pvpara\phmrg\posx-2147483648\posy2147483647\absw1\absh-1 a\par\pard b\par`, rtfFrames) + `}`
		}),
		doc("fields", func() string {
			return strings.Repeat(`{\field{\*\fldinst PAGE`, rtfFields) + `a\par}`
		}),
		doc("pictures", func() string {
			huge := hex.EncodeToString(pngImage(100_000, 100_000, 4))
			return `{\pict\pngblip ` + huge + `}{\pict\wmetafile8\picw2147483647\pich-2147483648\picscalex2147483647 010009}` +
				`{\pict\dibitmap0 2800}{\pict\macpict 0011}{\pict\jpegblip\bin2147483647 x` + strings.Repeat(`{\pict\pngblip `+hex.EncodeToString(pixelPNG())+`}`, rtfPictures) + `}`
		}),
		doc("notes", func() string {
			return strings.Repeat(`{\footnote{\footnote{\header a\par}{\*\annotation b}}\sect}`, rtfNotes) + `}` //nolint:misspell // \sect ends a section
		}),
	}
}
