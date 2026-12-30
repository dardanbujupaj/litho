package ooxml

import "testing"

// TestPresetColorSpelledOut reads each abbreviated preset colour name spelled
// out as well: both name one colour (ECMA-376 Part 1, 20.1.10.47
// ST_PresetColorVal lists the two spellings).
func TestPresetColorSpelledOut(t *testing.T) {
	t.Parallel()
	for short, long := range map[string]string{
		"dkBlue": "darkBlue", "ltBlue": "lightBlue", "medBlue": "mediumBlue",
		"medAquamarine": "mediumAquamarine", "medVioletRed": "mediumVioletRed",
	} {
		a, okA := PresetColor(short)
		b, okB := PresetColor(long)
		if !okA || !okB || a != b {
			t.Errorf("%s %v, %v; %s %v, %v: want one colour", short, a, okA, long, b, okB)
		}
	}
}
