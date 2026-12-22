package evidence

import "slices"

// UniqueOutcomeRefs excludes copies with a single visible original. Multi-input
// summaries remain distinct. Delivery links are independent of this projection.
func (g Graph) UniqueOutcomeRefs() []Ref {
	var out []Ref
	for ref, r := range g.records {
		if ref.Kind != KindObservation || g.ambiguous[ref] {
			continue
		}
		if len(r.Lineage) == 1 {
			ancestor := r.Lineage[0]
			if ancestor.Kind == KindObservation && !g.ambiguous[ancestor] && g.has(ancestor) {
				continue
			}
		}
		out = append(out, ref)
	}
	slices.SortFunc(out, compareRef)
	return out
}
