package odt

import "github.com/gotenberg/litho/pkg/internal/odf"

// maxStyleProps bounds the resolved properties a conversion remembers.
// Anti-DoS guard, not spec-mandated: a document names few table, row, cell
// and graphic styles, and one past the bound is resolved again each time it
// is used.
const maxStyleProps = 1024

// propsKey names what the properties of a style resolve from: the scope
// its name is looked up in, its family and name, the property element read
// and whether they are those of a text frame ([builder.bareFrame]).
type propsKey struct {
	scope              odf.Scope
	family, name, kind string
	textFrame          bool
}

// remembered returns the properties of k, which resolve builds the first
// time they are asked for: they are a function of k alone, the styles of the
// document being read-only once loaded, and no one writes an [odf.Props].
func (b *builder) remembered(k propsKey, resolve func() odf.Props) odf.Props {
	if p, ok := b.styleProps[k]; ok {
		return p
	}
	p := resolve()
	if len(b.styleProps) < maxStyleProps {
		if b.styleProps == nil {
			b.styleProps = map[propsKey]odf.Props{}
		}
		b.styleProps[k] = p
	}
	return p
}

// resolve returns the properties of kind the style family:name takes
// ([odf.Styles.Resolve]).
func (b *builder) resolve(family, name, kind string) odf.Props {
	return b.remembered(propsKey{scope: b.scope, family: family, name: name, kind: kind}, func() odf.Props {
		return b.styles.Resolve(b.scope, family, name, kind)
	})
}
