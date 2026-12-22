package evidence

import (
	"context"
	"errors"
	"slices"
)

// LinkQualification describes how strongly an input relation is established.
type LinkQualification string

const (
	LinkDirect       LinkQualification = "direct"
	LinkCorroborated LinkQualification = "corroborated"
	LinkDeclared     LinkQualification = "declared"
	LinkSuggested    LinkQualification = "suggested"
	LinkAmbiguous    LinkQualification = "ambiguous"
	LinkRejected     LinkQualification = "rejected"
)

// Link is a resolved, typed edge. Rejected and ambiguous links remain visible
// for diagnostics, but are never traversed by task slicing.
type Link struct {
	From, To      Ref
	Kind          RelationKind
	Qualification LinkQualification
	Reason        string
	Sources       []Ref
}

// Graph is an immutable, review-local index. Its maps are private so callers
// can only traverse links through the qualified accessors below.
type Graph struct {
	boundary           Boundary
	records            map[Ref]Record
	ambiguous          map[Ref]bool
	links              []Link
	byPair             map[edgePair][]int
	incoming, outgoing map[Ref][]int
	lineage            map[Ref][]Ref
	cycleEdges         map[edgePair]bool
	cycle              bool
}

type edgePair struct{ from, to Ref }

var errGraphLimit = errors.New("evidence graph limit exceeded")

func recordRef(r Record) Ref { return Ref{Kind: Kind(r.Envelope.Kind), Key: r.Envelope.Key} }

// ResolveLinks builds a deterministic index from already validated, scoped
// input. It independently enforces acquisition cutoffs for relation envelopes.
func ResolveLinks(ctx context.Context, in ValidatedInput) (Graph, error) {
	g := Graph{boundary: in.Snapshot.Boundary, records: make(map[Ref]Record), ambiguous: make(map[Ref]bool), byPair: make(map[edgePair][]int), incoming: make(map[Ref][]int), outgoing: make(map[Ref][]int), lineage: make(map[Ref][]Ref), cycleEdges: make(map[edgePair]bool)}
	if err := ctx.Err(); err != nil {
		return Graph{}, err
	}
	limit := maxRecords
	if in.Snapshot.Boundary.MaxRecords > 0 && in.Snapshot.Boundary.MaxRecords < limit {
		limit = in.Snapshot.Boundary.MaxRecords
	}
	if len(in.Records) > limit || len(in.Relations) > maxRelations {
		return Graph{}, errGraphLimit
	}
	for _, r := range in.Records {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
		if r.Envelope.Scope != g.boundary.Scope || r.Envelope.ObservedSeq == 0 || r.Envelope.ObservedSeq > g.boundary.KnownThrough {
			continue
		}
		ref := recordRef(r)
		if prior, ok := g.records[ref]; ok {
			if prior.Envelope.ContentID != r.Envelope.ContentID {
				g.ambiguous[ref] = true
			}
			continue
		}
		g.records[ref] = r
	}
	refs := make([]Ref, 0, len(g.records))
	for ref := range g.records {
		refs = append(refs, ref)
	}
	slices.SortFunc(refs, compareRef)
	// Native actor identities and explicit record lineage are indexed without
	// crossing their source/generation namespace.
	services := make(map[Ref][]Ref)
	for _, ref := range refs {
		r := g.records[ref]
		if actor, ok := r.Body.(ActorBody); ok && actor.Identity.Kind != "" {
			if _, exists := g.records[actor.Identity]; exists && actor.Identity != ref {
				g.ambiguous[actor.Identity] = true
			} else if !exists {
				g.records[actor.Identity] = r
			}
			if actor.Service != nil {
				services[*actor.Service] = append(services[*actor.Service], ref)
			}
		}
		if delegation, ok := r.Body.(DelegationBody); ok && delegation.Launch.Kind == KindDelegation && g.has(delegation.Launch) {
			g.lineage[ref] = append(g.lineage[ref], delegation.Launch)
		}
		if r.Supersedes != nil {
			g.lineage[ref] = append(g.lineage[ref], *r.Supersedes)
		}
		g.lineage[ref] = append(g.lineage[ref], r.Lineage...)
	}
	for _, actors := range services {
		if len(actors) < 2 {
			continue
		}
		for _, ref := range actors {
			g.ambiguous[ref] = true
			if actor, ok := g.records[ref].Body.(ActorBody); ok {
				g.ambiguous[actor.Identity] = true
			}
		}
	}
	// Reject cycles in supersession and provenance lineage before exposing edges.
	if err := g.checkDelegations(ctx); err != nil {
		return Graph{}, err
	}
	g.rejectLineageCycles()
	for _, rel := range in.Relations {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
		if rel.Envelope.Scope != g.boundary.Scope || rel.Envelope.ObservedSeq == 0 || rel.Envelope.ObservedSeq > g.boundary.KnownThrough {
			continue
		}
		link := Link{From: rel.From, To: rel.To, Kind: rel.Kind, Qualification: qualification(rel.Basis), Sources: slices.Clone(rel.Sources)}
		switch {
		case rel.Blocker != "":
			link.Qualification, link.Reason = LinkRejected, "blocked"
		case rel.From.Kind == "" || rel.To.Kind == "" || !g.has(rel.From) || !g.has(rel.To):
			link.Qualification, link.Reason = LinkRejected, "missing_or_ambiguous_endpoint"
		case g.ambiguous[rel.From] || g.ambiguous[rel.To]:
			link.Qualification, link.Reason = LinkAmbiguous, "ambiguous_endpoint"
		case rel.Kind == "":
			link.Qualification, link.Reason = LinkRejected, "missing_relation_kind"
		case !sourcesPresent(g, rel.Sources):
			link.Qualification, link.Reason = LinkAmbiguous, "missing_source_provenance"
		case g.cyclicEdge(rel.From, rel.To):
			link.Qualification, link.Reason = LinkRejected, "lineage_cycle"
		}
		g.links = append(g.links, link)
	}
	if err := g.qualifyLinks(ctx); err != nil {
		return Graph{}, err
	}
	slices.SortFunc(g.links, func(a, b Link) int {
		if n := compareRef(a.From, b.From); n != 0 {
			return n
		}
		if n := compareRef(a.To, b.To); n != 0 {
			return n
		}
		return cmpRelation(a.Kind, b.Kind)
	})
	for i, link := range g.links {
		pair := edgePair{link.From, link.To}
		g.byPair[pair] = append(g.byPair[pair], i)
		g.incoming[link.To] = append(g.incoming[link.To], i)
		g.outgoing[link.From] = append(g.outgoing[link.From], i)
		if link.Qualification == LinkRejected || link.Qualification == LinkAmbiguous || link.Qualification == LinkSuggested {
			continue
		}
		if link.Kind == RelationReturned {
			g.lineage[link.To] = append(g.lineage[link.To], link.Sources...)
		}
		if link.Kind == RelationLaunched {
			g.lineage[link.From] = append(g.lineage[link.From], link.To)
		}
	}
	g.rejectLineageCycles()
	for i := range g.links {
		link := &g.links[i]
		if g.cycleEdges[edgePair{link.From, link.To}] || g.ambiguous[link.From] || g.ambiguous[link.To] {
			if link.Qualification != LinkAmbiguous {
				link.Qualification, link.Reason = LinkRejected, "ambiguous_lineage"
			}
		}
	}
	return g, nil
}

func qualification(b RelationBasis) LinkQualification {
	switch string(b) {
	case "native_tool", "runner_report", "service_record", "snapshot", "human_decision":
		return LinkDirect
	case "declaration", "agent_report":
		return LinkDeclared
	case "derived":
		return LinkSuggested
	default:
		return LinkAmbiguous
	}
}

func compareRef(a, b Ref) int {
	if a.Kind < b.Kind {
		return -1
	}
	if a.Kind > b.Kind {
		return 1
	}
	return compareKey(a.Key, b.Key)
}
func cmpRelation(a, b RelationKind) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
func (g Graph) has(r Ref) bool { _, ok := g.records[r]; return ok }

func sourcesPresent(g Graph, sources []Ref) bool {
	for _, source := range sources {
		if !g.has(source) || g.ambiguous[source] {
			return false
		}
	}
	return true
}

func (g *Graph) rejectLineageCycles() {
	state := make(map[Ref]uint8)
	stack := make([]Ref, 0, 32)
	position := make(map[Ref]int)
	var visit func(Ref, int) bool
	visit = func(n Ref, depth int) bool {
		if depth > 256 {
			g.cycle = true
			g.ambiguous[n] = true
			return true
		}
		if state[n] == 1 {
			g.cycle = true
			start := position[n]
			cycle := stack[start:]
			for i, member := range cycle {
				g.ambiguous[member] = true
				g.cycleEdges[edgePair{member, cycle[(i+1)%len(cycle)]}] = true
			}
			return true
		}
		if state[n] == 2 {
			return g.ambiguous[n]
		}
		state[n] = 1
		position[n] = len(stack)
		stack = append(stack, n)
		cyclic := false
		for _, next := range g.lineage[n] {
			if visit(next, depth+1) {
				cyclic = true
			}
		}
		stack = stack[:len(stack)-1]
		delete(position, n)
		state[n] = 2
		if cyclic {
			g.ambiguous[n] = true
		}
		return cyclic
	}
	keys := make([]Ref, 0, len(g.lineage))
	for k := range g.lineage {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareRef)
	for _, k := range keys {
		visit(k, 0)
	}
}

func (g Graph) cyclicEdge(from, to Ref) bool {
	return g.cycleEdges[edgePair{from, to}]
}

// Lookup returns the unique indexed record or an explicit ambiguity result.
func (g Graph) Lookup(ref Ref) Link {
	if g.ambiguous[ref] {
		return Link{To: ref, Qualification: LinkAmbiguous, Reason: "duplicate_or_cyclic_identity"}
	}
	if !g.has(ref) {
		return Link{To: ref, Qualification: LinkRejected, Reason: "not_found"}
	}
	return Link{To: ref, Qualification: LinkDirect}
}

func (g Graph) Relations() []Link { return slices.Clone(g.links) }
func (g Graph) AcceptedRelations() []Link {
	out := make([]Link, 0, len(g.links))
	for _, l := range g.links {
		if l.Qualification == LinkDirect || l.Qualification == LinkCorroborated || l.Qualification == LinkDeclared {
			out = append(out, l)
		}
	}
	return out
}

// ProofEligible excludes declared, suggested, ambiguous and contextual edges
// from claims that require observed execution or effects.
func (l Link) ProofEligible() bool {
	if l.Qualification != LinkDirect && l.Qualification != LinkCorroborated {
		return false
	}
	switch l.Kind {
	case RelationAnswered, RelationReturned, RelationAcknowledged, RelationApplied, RelationChanged, RelationProduced, RelationObserved, RelationAttempted:
		return true
	default:
		return false
	}
}
func (g Graph) Related(from, to Ref) Link {
	if indices := g.byPair[edgePair{from, to}]; len(indices) > 0 {
		if len(indices) > 1 {
			return Link{From: from, To: to, Qualification: LinkAmbiguous, Reason: "multiple_relation_kinds"}
		}
		return g.links[indices[0]]
	}
	return Link{From: from, To: to, Qualification: LinkRejected, Reason: "not_found"}
}
func (g Graph) Lineages(ref Ref) []Ref { return slices.Clone(g.lineage[ref]) }
func (g Graph) HasRejectedCycle() bool { return g.cycle }

// Incoming and Outgoing preserve the recorded direction even in reverse lookups.
func (g Graph) Incoming(r Ref) []Link { return g.indexed(g.incoming[r]) }
func (g Graph) Outgoing(r Ref) []Link { return g.indexed(g.outgoing[r]) }
func (g Graph) indexed(indices []int) []Link {
	links := make([]Link, 0, len(indices))
	for _, i := range indices {
		links = append(links, g.links[i])
	}
	return links
}
