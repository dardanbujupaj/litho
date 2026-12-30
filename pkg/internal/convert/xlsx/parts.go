package xlsx

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// relationships returns the relationships of the part source (ECMA-376
// Part 2, 9.3.2), none for a relationships part that does not parse, which
// is warned of: every part they lead to is left out.
func (r *reader) relationships(source string) []ooxml.Relationship {
	rels, err := r.pkg.Relationships(r.ctx, source)
	if err != nil && !r.stop(err) {
		r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the relationships of %s do not parse; the parts they lead to are left out: %v", warn.Shown(source), err))
	}
	return rels
}

// relationship returns the relationship id of the part source, false for
// none.
func (r *reader) relationship(source, id string) (ooxml.Relationship, bool) {
	r.relationships(source)
	return r.pkg.RelationshipByID(r.ctx, source, id)
}

// related returns the part source relates to by the type relType, "" for
// none. A relationship to a part the package lacks is warned of with the
// given effect, in a message that calls the part what and says what is lost
// with it.
func (r *reader) related(source, relType, what string, effect warn.Effect, lost string) string {
	rels := r.relationships(source)
	name := r.pkg.RelatedPart(r.ctx, source, relType)
	if name != "" {
		return name
	}
	for _, rel := range rels {
		if rel.Type == relType && !rel.External {
			r.warn(warn.PartMalformed, effect, what+" is missing; "+lost)
			break
		}
	}
	return ""
}

// partOf returns the part the relationship id of source leads to, "" when it
// leads to none: source has no such relationship, or the relationship leads
// out of the package, to a part the package lacks or, unless relType is "",
// is of another type. The message missing then warns of what is left out.
func (r *reader) partOf(source, id, relType, missing string) string {
	rel, ok := r.relationship(source, id)
	if ok && !rel.External && (relType == "" || rel.Type == relType) && r.pkg.Has(rel.Target) {
		return rel.Target
	}
	r.warn(warn.PartMalformed, warn.Omitted, missing)
	return ""
}
