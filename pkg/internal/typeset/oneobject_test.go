package typeset

import "testing"

func TestOneObject(t *testing.T) {
	t.Parallel()

	fill, both := &Path{Fill: &Fill{}}, &Path{Fill: &Fill{}, Stroke: &Stroke{}}
	for name, c := range map[string]struct {
		content []Fragment
		want    bool
	}{
		"nothing":            {nil, false},
		"a filled path":      {[]Fragment{fill}, true},
		"filled and stroked": {[]Fragment{both}, false},
		"an image":           {[]Fragment{&Image{}}, true},
		"text":               {[]Fragment{&Text{}}, false},
		"two paths":          {[]Fragment{fill, fill}, false},
		"in a plain group":   {[]Fragment{&Group{Opacity: 1, Content: []Fragment{fill}}}, true},
		"in a blended group": {[]Fragment{&Group{Opacity: 1, Blend: BlendMultiply, Content: []Fragment{fill}}}, false},
	} {
		if got := OneObject(c.content); got != c.want {
			t.Errorf("%s: %t, want %t", name, got, c.want)
		}
	}
}
