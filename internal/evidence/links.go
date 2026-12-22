package evidence

import (
	"context"
	"slices"
)

// TaskSlice is the explicit, review-local membership set for one task. It does
// not infer membership from a shared session, principal, repository or link.
type TaskSlice struct {
	Task    Ref
	Members []Ref
	Links   []Link
	Gaps    []Ref
}

func (s TaskSlice) Contains(ref Ref) bool { return slices.Contains(s.Members, ref) }

// SliceTask includes only members explicitly declared by the task record or
// by an accepted member relation. Contextual and rejected edges are retained
// for callers to inspect but never transfer evidence.
func SliceTask(ctx context.Context, g Graph, task Ref) (TaskSlice, error) {
	out := TaskSlice{Task: task}
	if err := ctx.Err(); err != nil {
		return TaskSlice{}, err
	}
	if g.ambiguous[task] || !g.has(task) {
		out.Gaps = append(out.Gaps, task)
		return out, nil
	}
	members := map[Ref]bool{task: true}
	if rec, ok := g.records[task]; ok {
		if body, ok := rec.Body.(TaskBody); ok {
			for _, ref := range body.MemberRefs {
				if err := ctx.Err(); err != nil {
					return TaskSlice{}, err
				}
				if ref.Kind == "" || !g.has(ref) || g.ambiguous[ref] {
					out.Gaps = append(out.Gaps, ref)
					continue
				}
				members[ref] = true
			}
		}
	}
	for _, link := range g.links {
		if err := ctx.Err(); err != nil {
			return TaskSlice{}, err
		}
		if link.Kind != RelationMember || link.From != task {
			continue
		}
		out.Links = append(out.Links, link)
		if link.Qualification == LinkDirect || link.Qualification == LinkCorroborated || link.Qualification == LinkDeclared {
			members[link.To] = true
		} else {
			out.Gaps = append(out.Gaps, link.To)
		}
	}
	for ref := range members {
		out.Members = append(out.Members, ref)
	}
	slices.SortFunc(out.Members, compareRef)
	slices.SortFunc(out.Gaps, compareRef)
	slices.SortFunc(out.Links, func(a, b Link) int { return compareRef(a.To, b.To) })
	return out, nil
}
