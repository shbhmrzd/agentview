package evidence

import "context"

// NativeCall identifies one native request within a task and participant.
// The source and generation come from each endpoint's own envelope.
type NativeCall struct {
	Task, Participant Ref
	Session, ID       string
}
type callKey struct {
	Source     string
	Generation uint64
	NativeCall
}

func nativeKey(r Record, c *NativeCall) (callKey, bool) {
	if c == nil || c.ID == "" || c.Session == "" || validateRef(c.Task, KindTask) != nil || validateRef(c.Participant, KindActor) != nil {
		return callKey{}, false
	}
	return callKey{r.Envelope.Key.Source, r.Envelope.Key.Generation, *c}, true
}

func typedEndpoints(k RelationKind, from, to Kind) bool {
	switch k {
	case RelationMember:
		return from == KindTask && to != KindTask
	case RelationRequires:
		return from == KindTask && to == KindRequirement
	case RelationGoverns:
		return from == KindGrant && to == KindAction
	case RelationAssigned:
		return from == KindTask && to == KindDelegation
	case RelationLaunched:
		return from == KindDelegation && to == KindActor
	case RelationReturned:
		return from == KindDelegation && to == KindObservation
	case RelationAcknowledged, RelationApplied:
		return from == KindObservation && to == KindAction
	case RelationAttempted:
		return from == KindAction && to == KindAttempt
	case RelationAnswered:
		return from == KindAttempt && to == KindObservation
	case RelationChanged:
		return from == KindAttempt && to == KindEffect
	case RelationProduced:
		return from == KindEffect && to == KindArtifact
	case RelationEvaluated:
		return from == KindAttempt && to == KindArtifact
	case RelationUsed:
		return from == KindAttempt && to == KindVerifier
	case RelationObserved:
		return from == KindObservation && to == KindArtifact
	case RelationReported:
		return from == KindActor && to == KindClaim
	case RelationTests:
		return from == KindVerifier && to == KindRequirement
	case RelationTargets:
		return from == KindClaim && to == "proposition"
	case RelationTracks:
		return from == KindDisposition && (to == KindRequirement || to == "finding")
	case RelationRelated:
		return true
	}
	return false
}

// Count the complete selected population, not only candidates with a proposed
// edge. A later duplicate can make a previously unique join ambiguous.
func (g *Graph) qualifyLinks(ctx context.Context) error {
	requests, answers := map[callKey]int{}, map[callKey]int{}
	calls := map[Ref]callKey{}
	for ref, r := range g.records {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch body := r.Body.(type) {
		case AttemptBody:
			if k, ok := nativeKey(r, body.Call); ok {
				requests[k]++
				calls[ref] = k
			}
		case ObservationBody:
			if k, ok := nativeKey(r, body.Call); ok {
				answers[k]++
				calls[ref] = k
			}
		}
	}
	for i := range g.links {
		if err := ctx.Err(); err != nil {
			return err
		}
		l := &g.links[i]
		if !typedEndpoints(l.Kind, l.From.Kind, l.To.Kind) {
			l.Qualification, l.Reason = LinkRejected, "wrong_endpoint"
			continue
		}
		if l.Qualification != LinkDirect {
			continue
		}
		switch l.Kind {
		case RelationAnswered:
			k, ok := calls[l.From]
			o, observed := g.records[l.To].Body.(ObservationBody)
			if !ok || k != calls[l.To] || requests[k] != 1 || answers[k] != 1 || !observed || o.Producer != k.Participant || o.Attempt != nil && *o.Attempt != l.From {
				l.Qualification, l.Reason = LinkAmbiguous, "unconfirmed_pair"
			}
		case RelationAttempted:
			a, ok := g.records[l.To].Body.(AttemptBody)
			if !ok || a.Action != l.From {
				l.Qualification, l.Reason = LinkRejected, "wrong_action"
			}
		case RelationReturned:
			d, ok := g.records[l.From].Body.(DelegationBody)
			o, observed := g.records[l.To].Body.(ObservationBody)
			if !ok || !observed || d.Child == nil || o.Producer != *d.Child || o.Launch == nil || *o.Launch != d.Launch || o.Recipient == nil || *o.Recipient != d.Parent {
				l.Qualification, l.Reason = LinkAmbiguous, "unconfirmed_return"
			}
		case RelationLaunched:
			d, ok := g.records[l.From].Body.(DelegationBody)
			if !ok || d.Child == nil || *d.Child != l.To || !g.has(d.Launch) {
				l.Qualification, l.Reason = LinkAmbiguous, "unconfirmed_launch"
			}
		}
	}
	return nil
}

// Topological traversal is scoped by task. Nodes downstream of a cycle cannot
// establish a delegation chain. A shared descendant uses the longest path.
func (g *Graph) checkDelegations(ctx context.Context) error {
	type vertex struct{ task, actor Ref }
	type edge struct {
		to         vertex
		assignment Ref
	}
	edges := map[vertex][]edge{}
	parents, depth := map[vertex]int{}, map[vertex]int{}
	for ref, r := range g.records {
		d, ok := r.Body.(DelegationBody)
		if !ok || d.Child == nil {
			continue
		}
		src, dst := vertex{d.Task, d.Parent}, vertex{d.Task, *d.Child}
		edges[src] = append(edges[src], edge{dst, ref})
		parents[dst]++
	}
	var queue []vertex
	for v := range edges {
		if parents[v] == 0 {
			queue = append(queue, v)
		}
	}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := queue[0]
		queue = queue[1:]
		for _, e := range edges[v] {
			depth[e.to] = max(depth[e.to], depth[v]+1)
			if depth[e.to] > 32 {
				return errGraphLimit
			}
			parents[e.to]--
			if parents[e.to] == 0 {
				queue = append(queue, e.to)
			}
		}
	}
	for v, children := range edges {
		if parents[v] == 0 {
			continue
		}
		g.cycle = true
		for _, e := range children {
			g.ambiguous[e.assignment] = true
		}
	}
	return nil
}
