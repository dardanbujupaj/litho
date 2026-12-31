package xlsx

import "github.com/gotenberg/litho/pkg/internal/warn"

// related returns the part source relates to by the type relType, "" for
// none. A relationship to a part the package lacks is warned of with the
// given effect, in a message that calls the part what and says what is lost
// with it.
func (r *reader) related(source, relType, what string, effect warn.Effect, lost string) string {
	if name := r.pkg.RelatedPart(r.ctx, source, relType); name != "" {
		return name
	}
	rels, _ := r.pkg.Relationships(r.ctx, source) // the package reports a part that does not parse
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
	rel, ok := r.pkg.RelationshipByID(r.ctx, source, id)
	if ok && !rel.External && (relType == "" || rel.Type == relType) && r.pkg.Has(rel.Target) {
		return rel.Target
	}
	r.warn(warn.PartMalformed, warn.Omitted, missing)
	return ""
}
