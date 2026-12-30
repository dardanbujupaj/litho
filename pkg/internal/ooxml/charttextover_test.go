package ooxml

import "testing"

// TestTextPropsOver lays each property a chart text states over those of its
// chart style, and keeps those of the style it does not state.
func TestTextPropsOver(t *testing.T) {
	t.Parallel()
	own := textProps{stacked: true, kern: 12, hasKern: true, underline: true, hasUnderline: true}
	if got := (textProps{}).over(own); got != own {
		t.Errorf("over a style that states nothing: %+v, want %+v", got, own)
	}
	if got := own.over(textProps{}); got != own {
		t.Errorf("a text that states nothing: %+v, want the style's %+v", got, own)
	}
	if got := own.over(textProps{hasUnderline: true}); got.underline {
		t.Error("a text that states no underline is underlined as its style is")
	}
}
