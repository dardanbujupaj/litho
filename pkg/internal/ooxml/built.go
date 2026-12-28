package ooxml

import (
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// built are the parts of a package made in memory from a source of another
// format, none of them written or parsed.
type built struct {
	trees map[string]builtTree
	data  map[string]func() io.Reader
}

// builtTree is an XML part made as its element tree, and what it holds of
// the memory budget.
type builtTree struct {
	root *Element
	hold office.TreeHold
}

// NewPackage returns a package that holds no part, for a caller that adds
// them: a document of another format read into the parts of its
// OOXML counterpart, whose converter then reads it as it reads a file. mem is
// the memory budget of the conversion, nil for none.
func NewPackage(mem *limits.Budget) *Package {
	return &Package{
		defaults:  map[string]string{},
		overrides: map[string]string{},
		rels:      map[string][]Relationship{},
		spent:     &spent{},
		mem:       mem,
		built:     built{trees: map[string]builtTree{}, data: map[string]func() io.Reader{}},
	}
}

// AddTree adds the XML part name, whose element tree is root and whose
// share of the memory budget is hold. The first parse of the part hands the
// tree over: the package keeps none of it. It fails with
// limits.ErrInputTooLarge past [MaxElements] for the package or
// [models.Limits.MaxConvertDepth], as a parse does.
func (p *Package) AddTree(name string, root *Element, hold office.TreeHold) error {
	maxDepth := p.mem.Limits().MaxConvertDepth
	type level struct {
		kids []*Element
	}
	stack := []level{{[]*Element{root}}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if len(top.kids) == 0 {
			stack = stack[:len(stack)-1]
			continue
		}
		e := top.kids[0]
		top.kids = top.kids[1:]
		if p.spent.elements++; p.spent.elements > MaxElements {
			return fmt.Errorf("%w: more than %d XML elements", limits.ErrInputTooLarge, MaxElements)
		}
		if len(e.Children) > 0 {
			if len(stack) > maxDepth {
				return limits.TooDeep(maxDepth)
			}
			stack = append(stack, level{e.Children})
		}
	}
	p.built.trees[partKey(name)] = builtTree{root: root, hold: hold}
	return nil
}

// AddPart adds the part name, whose bytes open reads from the start each
// time it is called.
func (p *Package) AddPart(name string, open func() io.Reader) { p.built.data[partKey(name)] = open }

// Relate adds a relationship to the part source, "" for the package.
func (p *Package) Relate(source string, r Relationship) {
	key := partKey(source)
	p.rels[key] = append(p.rels[key], r)
}

// has reports whether the part name was added.
func (b *built) has(name string) bool {
	key := partKey(name)
	_, tree := b.trees[key]
	_, data := b.data[key]
	return tree || data
}

// builtPart opens the part name an [Package.AddPart] added, nil for none.
func (p *Package) builtPart(name string) io.ReadCloser {
	open := p.built.data[partKey(name)]
	if open == nil {
		return nil
	}
	return &partReader{rc: io.NopCloser(open()), p: p, name: name, limit: min(office.DefaultMaxEntryBytes, office.MaxPackageBytes-p.spent.read)}
}

// takeTree hands over the tree of the part name, false when it was not
// added or was handed over before.
func (p *Package) takeTree(name string) (*Element, office.TreeHold, bool, error) {
	key := partKey(name)
	t, ok := p.built.trees[key]
	if !ok {
		return nil, office.TreeHold{}, false, nil
	}
	if t.root == nil {
		return nil, office.TreeHold{}, true, fmt.Errorf("%w: part %s was read before", ErrNoPart, warn.Shown(name))
	}
	p.built.trees[key] = builtTree{}
	return t.root, t.hold, true, nil
}
