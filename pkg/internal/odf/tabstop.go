package odf

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// tabTypes maps style:type of a style:tab-stop (ODF 1.3, Part 3,
// 19.502) to its alignment.
var tabTypes = map[string]css.TabAlign{"left": css.TabLeft, "center": css.TabCenter, "right": css.TabRight, "char": css.TabDecimal}

// TabStop reads a style:tab-stop (ODF 1.3, Part 3, 17.8): its position as
// written, its alignment and its leader. It reports false for a stop without
// a position. warned gets what of the stop is not drawn as the file asks,
// under a key that names the attribute.
func TabStop(t *Element, warned func(key string, code warn.Code, effect warn.Effect, msg string)) (css.TabStop, bool) {
	pos, ok := Length(t.A(NSStyle, "position"))
	if !ok {
		return css.TabStop{}, false
	}
	stop := css.TabStop{Pos: pos, Align: tabTypes[t.A(NSStyle, "type")]}
	switch leader := t.A(NSStyle, "leader-text"); leader {
	case ".", "…":
		stop.Leader = css.TabLeaderDots
	case "-":
		stop.Leader = css.TabLeaderHyphens
	case "_":
		stop.Leader = css.TabLeaderUnderscore
	case "·":
		stop.Leader = css.TabLeaderMiddleDots
	case " ":
	case "":
		switch t.A(NSStyle, "leader-style") {
		case "dotted":
			stop.Leader = css.TabLeaderDots
		case "dash", "long-dash", "dot-dash", "dot-dot-dash":
			stop.Leader = css.TabLeaderHyphens
		case "solid":
			stop.Leader = css.TabLeaderUnderscore
		case "wave":
			warned("tab-leader", warn.ContentUnsupported, warn.Omitted, "a wavy tab leader is not drawn")
		}
	default:
		// The nearest to a character no leader has is dots.
		stop.Leader = css.TabLeaderDots
		warned("tab-leader", warn.ContentUnsupported, warn.Approximated, "a tab leader character other than . - _ · is drawn as dots")
	}
	// The layout aligns a decimal stop on the decimal separator of the
	// paragraph's language, whatever style:char says.
	if c := t.A(NSStyle, "char"); stop.Align == css.TabDecimal && c != "" && c != "." && c != "," {
		warned("tab-char", warn.ContentUnsupported, warn.Approximated, "a tab stop aligning on a character other than . and , aligns on the decimal separator")
	}
	return stop, true
}
