package symbolfont

// Recodes reports whether family is a symbol font whose codes [Recode]
// recodes through LibreOffice's tables (fontcvt.cxx), as opposed to
// OpenSymbol, StarSymbol or a text font, whose characters stay.
func Recodes(family string) bool {
	_, ok := symbolFonts[familyKey(family)]
	return ok
}

// Lookup returns the OpenSymbol code point LibreOffice's recoding table
// gives code in the symbol font family (fontcvt.cxx): code is a code from
// 0x20 to 0xFF, or that code in the private use area at U+F000. It is
// false for a family that is no symbol font [Recodes] knows, a code out of
// that range, or a code the table leaves out.
func Lookup(family string, code rune) (rune, bool) {
	table, ok := symbolFonts[familyKey(family)]
	if !ok {
		return 0, false
	}
	c := symbolCode(code)
	if c < 0 || table[c-0x20] == 0 {
		return 0, false
	}
	return table[c-0x20], true
}
