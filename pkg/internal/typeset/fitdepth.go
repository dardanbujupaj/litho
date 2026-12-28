package typeset

// FitDepth returns frags with its groups nested at most room deep, room 1 at
// least: every fragment stays and stands where it did. A group past the room
// is painted beside the group that held it, under the product of the two
// transforms and opacities. lossy reports that such a group lost what the one
// around it painted it under: a clip, a blend mode, or its place in a
// transparency group. A plain group ([Group]) past the room is replaced by its
// content, which loses nothing.
//
// The nesting is bounded because each group writes one q operator
// ([limits.MaxGroupDepth]).
func FitDepth(frags []Fragment, room int) (fitted []Fragment, lossy bool) {
	if groupDepth(frags) <= max(room, 1) {
		return frags, false
	}
	var f depthFitter
	return f.level(frags, max(room, 1)), f.lossy
}

// groupDepth returns how deep the groups of frags nest.
func groupDepth(frags []Fragment) int {
	d := 0
	for _, f := range frags {
		if g, ok := f.(*Group); ok && g != nil {
			d = max(d, 1+groupDepth(g.Content))
		}
	}
	return d
}

type depthFitter struct{ lossy bool }

// level returns frags with room levels of groups.
func (d *depthFitter) level(frags []Fragment, room int) []Fragment {
	out := make([]Fragment, 0, len(frags))
	for _, f := range frags {
		g, ok := f.(*Group)
		if !ok || g == nil || groupDepth(g.Content) < room {
			out = append(out, f)
			continue
		}
		if room > 1 {
			c := *g
			c.Content = d.level(g.Content, room-1)
			out = append(out, &c)
			continue
		}
		out = d.hoist(out, g)
	}
	return out
}

// hoist appends to out the content of g in groups that hold no group.
func (d *depthFitter) hoist(out []Fragment, g *Group) []Fragment {
	var run []Fragment
	flush := func() {
		if len(run) > 0 {
			c := *g
			c.Content = run
			out = append(out, &c)
			run = nil
		}
	}
	var walk func(content []Fragment)
	walk = func(content []Fragment) {
		for _, f := range content {
			in, ok := f.(*Group)
			switch {
			case !ok || in == nil:
				run = append(run, f)
			case in.plain():
				walk(in.Content)
			default:
				flush()
				out = d.hoist(out, d.merged(g, in))
			}
		}
	}
	walk(g.Content)
	flush()
	return out
}

// plain reports a group that paints its content as a sequence does.
func (g *Group) plain() bool {
	return (g.Transform == Matrix{} || g.Transform == Identity) && g.Clip == nil && (g.Opacity == 0 || g.Opacity == 1) &&
		g.Blend == BlendNormal && !g.OnPaper && g.Transparency == nil && g.Late == nil
}

// merged returns the group in, which g holds, as it stands beside g.
func (d *depthFitter) merged(g, in *Group) *Group {
	c := *in
	outer, inner := g.Transform, in.Transform
	if outer == (Matrix{}) {
		outer = Identity
	}
	if inner == (Matrix{}) {
		inner = Identity
	}
	if g.Clip != nil {
		if in.Clip == nil && inner == Identity {
			c.Clip = g.Clip
		} else {
			d.lossy = true
		}
	}
	c.Transform = Matrix{
		A: float64(inner.A*outer.A) + float64(inner.B*outer.C),
		B: float64(inner.A*outer.B) + float64(inner.B*outer.D),
		C: float64(inner.C*outer.A) + float64(inner.D*outer.C),
		D: float64(inner.C*outer.B) + float64(inner.D*outer.D),
		E: float64(inner.E*outer.A) + float64(inner.F*outer.C) + outer.E,
		F: float64(inner.E*outer.B) + float64(inner.F*outer.D) + outer.F,
	}
	if g.Opacity > 0 && g.Opacity < 1 {
		o := in.Opacity
		if o == 0 {
			o = 1
		}
		c.Opacity = o * g.Opacity
	}
	if g.Blend != BlendNormal && in.Blend == BlendNormal {
		c.Blend = g.Blend
	}
	d.lossy = d.lossy || g.Transparency != nil || g.Blend != BlendNormal && in.Blend != BlendNormal
	return &c
}
