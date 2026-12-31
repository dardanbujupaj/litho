package odf

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

func TestTabStop(t *testing.T) {
	t.Parallel()
	const stop = `<style:tab-stop xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" `
	for attrs, want := range map[string]struct {
		stop   css.TabStop
		ok     bool
		warned []string
	}{
		`style:position="1in"`:                                                   {css.TabStop{Pos: 72}, true, nil},
		`style:position="-1in" style:type="right"`:                               {css.TabStop{Pos: -72, Align: css.TabRight}, true, nil},
		`style:position="1in" style:type="center" style:leader-text="·"`:         {css.TabStop{Pos: 72, Align: css.TabCenter, Leader: css.TabLeaderMiddleDots}, true, nil},
		`style:position="1in" style:type="char" style:char=","`:                  {css.TabStop{Pos: 72, Align: css.TabDecimal}, true, nil},
		`style:position="1in" style:type="char" style:char=":"`:                  {css.TabStop{Pos: 72, Align: css.TabDecimal}, true, []string{"tab-char"}},
		`style:position="1in" style:leader-style="dotted"`:                       {css.TabStop{Pos: 72, Leader: css.TabLeaderDots}, true, nil},
		`style:position="1in" style:leader-style="dotted" style:leader-text=" "`: {css.TabStop{Pos: 72}, true, nil},
		`style:position="1in" style:leader-style="none" style:leader-text="."`:   {css.TabStop{Pos: 72, Leader: css.TabLeaderDots}, true, nil},
		`style:position="1in" style:leader-text="*"`:                             {css.TabStop{Pos: 72, Leader: css.TabLeaderDots}, true, []string{"tab-leader"}},
		`style:position="1in" style:leader-style="wave"`:                         {css.TabStop{Pos: 72}, true, []string{"tab-leader"}},
		`style:type="right"`: {},
	} {
		el, err := ParseXML(t.Context(), []byte(stop+attrs+"/>"))
		if err != nil {
			t.Fatal(err)
		}
		var warned []string
		got, ok := TabStop(el, func(key string, _ warn.Code, _ warn.Effect, _ string) { warned = append(warned, key) })
		if got != want.stop || ok != want.ok || !slices.Equal(warned, want.warned) {
			t.Errorf("%s: %+v, %v, warned of %q; want %+v, %v, %q", attrs, got, ok, warned, want.stop, want.ok, want.warned)
		}
	}
}
