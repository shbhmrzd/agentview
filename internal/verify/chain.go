package verify

import (
	"context"
	"fmt"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// TreeLink uses zero for the root and 1..N for the supplied files.
// Request and Receipt are one-based positions in Parent. A zero Child
// means there was no unique verified edge to a supplied file.
type TreeLink struct {
	Parent  int    `json:"parent"`
	Request int    `json:"request"`
	Receipt int    `json:"receipt,omitempty"`
	Child   int    `json:"child,omitempty"`
	Reason  string `json:"reason"`
}

// LinkDelegationTree follows supported launches from source zero. Sources are
// frozen normalized reads in caller order and may contain unrelated inputs.
func LinkDelegationTree(ctx context.Context, sources [][]observe.Event) ([]TreeLink, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return []TreeLink{}, nil
	}
	if len(sources) > 33 {
		return nil, fmt.Errorf("too many related files")
	}

	// childInventory indexes only the related files. Its one-based child
	// number then matches the corresponding zero-based slot in sources.
	inv := childInventory{sources: make([]handoffSource, len(sources)-1), byID: handoffIndex{}, byPath: handoffIndex{}}
	root := sourceIdentity(sources[0], true)
	// A descendant cannot reuse the recorded root identity.
	if root.agent == "codex" {
		inv.byID.note(root.session, -1)
	}
	inv.byPath.note(root.task, -1)
	for i := 1; i < len(sources); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		child := sourceIdentity(sources[i], true)
		inv.sources[i-1] = child
		inv.byID.note(child.owner(), i)
		inv.byPath.note(child.task, i)
	}

	// First gather candidate edges reachable from the root, even when a
	// second claim to a child is discovered after processing its descendants.
	claims := make([]int, len(sources))
	seen := map[int]bool{0: true}
	queue := []int{0}
	links := []TreeLink{}
	for len(queue) > 0 {
		pi := queue[0]
		queue = queue[1:]
		parent, p := sources[pi], root
		if pi != 0 {
			p = inv.sources[pi-1]
			// link checks that a standalone parent is a root. Here the incoming
			// edge has already checked this source's identity and direct ancestry.
			// Keep its own session and source intact for directChildOf.
			p.agentID, p.parent = "", ""
		}
		if p.valid && p.agent == "claude" {
			parent = treePairs(parent)
		}
		x := indexLaunches(parent)
		for i := range parent {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !launchRequest(&parent[i]) {
				continue
			}
			d := Delegation{Request: i + 1, Status: "ambiguous"}
			d.link(parent, p, x, inv, true)
			edge := TreeLink{Parent: pi, Request: i + 1, Receipt: d.Receipt, Child: d.Child, Reason: d.Reason}
			if edge.Reason == "child_identity_conflict" {
				edge.Reason = "identity_conflict"
			}
			if d.Child > 0 {
				claims[d.Child]++
				edge.Reason = "linked"
				if !seen[d.Child] {
					seen[d.Child] = true
					queue = append(queue, d.Child)
				}
			}
			links = append(links, edge)
		}
	}
	// Breadth-first order lets us discard every descendant of a disputed
	// edge. Never choose an owner by arrival or file order.
	reachable := map[int]bool{0: true}
	result := links[:0]
	for _, edge := range links {
		if !reachable[edge.Parent] {
			continue
		}
		if edge.Child != 0 {
			if claims[edge.Child] != 1 || reachable[edge.Child] {
				edge.Child, edge.Reason = 0, "identity_conflict"
			} else {
				reachable[edge.Child] = true
			}
		}
		result = append(result, edge)
	}
	return result, ctx.Err()
}

// The ordinary streaming tracker interrupts pending calls at every unknown
// record. Replay only for a validated Claude snapshot where all remaining
// unsupported records are neutral to tool identity. This does not establish
// a child return or remove a coverage gap from the audit.
func treePairs(events []observe.Event) []observe.Event {
	tracker := observe.NewCallTracker(nil)
	defer tracker.Close()
	out := make([]observe.Event, len(events))
	for i, e := range events {
		if !treeNeutral(e) {
			tracker.Apply(&e)
		}
		out[i] = e
	}
	return out
}

func treeNeutral(e observe.Event) bool {
	// A native item without a call ID cannot identify a launch. Leave its
	// gap in the audit and never re-pair Codex calls across such a gap.
	if e.Kind == "record.unsupported" && e.Agent == "codex" {
		return e.NativeType == "response_item:function_call_output" && e.NativeID != "" && e.ToolCallID == ""
	}
	return pairingNeutral(e) || e.Kind == "record.unsupported" && e.Agent == "claude" && e.NativeType == "system:informational"
}

// Only a native thread spawn can explain a copied prefix. One ordinal can
// cover several message blocks. Require the complete prefix and the first local record,
// with no missing ordinals where inherited work might be counted as local.
func boundedSpawn(events []observe.Event) bool {
	first := &events[0]
	start := first.AgentContext.HistoryStartOrdinal
	if first.Agent != "codex" || !first.CodexSpawnParentMatched || first.ParentThreadID == "" ||
		first.ParentThreadID != first.ForkedFromID || start == nil || *start < 2 || *start >= uint64(len(events)) {
		return false
	}
	var ordinal uint64
	for i := range events {
		e := &events[i]
		if i > 0 && events[i-1].Source.Offset != e.Source.Offset {
			ordinal++
		}
		if e.SourceOrdinal == nil || *e.SourceOrdinal != ordinal || e.Inherited != (ordinal > 0 && ordinal < *start) ||
			e.AgentContext.ForkedFromID != first.ParentThreadID || e.AgentContext.ParentThreadID != first.ParentThreadID ||
			e.ForkedFromID != "" && e.ForkedFromID != first.ParentThreadID {
			return false
		}
	}
	return ordinal >= *start
}
