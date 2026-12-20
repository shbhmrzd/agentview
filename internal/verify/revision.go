package verify

import (
	"github.com/shbhmrzd/agentview/internal/observe"
)

// RevisionComparison compares recorded commits only. Even matching observations
// cannot establish identical workspaces, ignored files or test environments.
// No path, Git object ID, command, output or native call ID is exported.
type RevisionComparison struct {
	Status string            `json:"status"`
	Reason string            `json:"reason"`
	Parent *RevisionEvidence `json:"parent,omitempty"`
	Before *RevisionEvidence `json:"before,omitempty"`
	After  *RevisionEvidence `json:"after,omitempty"`
}

// RevisionEvidence locates one status observation within its own transcript.
type RevisionEvidence struct {
	RequestOffset int64 `json:"request_offset"`
	ResultOffset  int64 `json:"result_offset"`
}

// CompareRevision is the single-attempt form of CompareRevisions.
func CompareRevision(parent, child []observe.Event, check Check) RevisionComparison {
	return CompareRevisions(parent, child, []Check{check})[0]
}

// CompareRevisions takes two already linked, complete reads and Check values
// from Analyze(child). It does not infer delegation or order across sources.
// Index the tool observations once, even when scope rows repeat an attempt.
func CompareRevisions(parent, child []observe.Event, checks []Check) []RevisionComparison {
	out := make([]RevisionComparison, len(checks))
	if len(checks) == 0 {
		return out
	}
	p, c := revisionCalls(parent), revisionCalls(child)
	attempts := make(map[Ref]int, len(c))
	for i, call := range c {
		attempts[call.req] = i
	}
	for i, check := range checks {
		out[i] = compareRecordedRevision(p, c, attempts[check.Request], check)
	}
	return out
}

type revisionCall struct {
	index             int
	req, res          Ref
	dir, command, oid string
	status, isolated  bool
}

func (c revisionCall) evidence() *RevisionEvidence {
	if !c.status {
		return nil
	}
	return &RevisionEvidence{RequestOffset: c.req.Offset, ResultOffset: c.res.Offset}
}

func compareRecordedRevision(parent, child []revisionCall, i int, check Check) RevisionComparison {
	r := RevisionComparison{Status: "unknown"}
	if len(parent) == 0 || len(child) == 0 {
		r.Reason = "Comparison requires complete histories with uniquely paired, terminal tool calls."
		return r
	}
	target := parent[len(parent)-1]
	r.Parent = target.evidence()
	if !target.status || !target.isolated || target.oid == "" {
		r.Reason = "The last parent tool must record a complete, clean Git status."
		return r
	}
	if i < 1 || i+1 >= len(child) || check.Result == nil || check.nested || !check.established() ||
		check.Scope.Tool != "go test" || check.Outcome == OutcomeRanNoTests {
		r.Reason = "A completed direct Go test needs Git status immediately before and after it."
		return r
	}
	before, test, after := child[i-1], child[i], child[i+1]
	r.Before, r.After = before.evidence(), after.evidence()
	switch {
	case !before.isolated || !test.isolated || !after.isolated || test.res != *check.Result ||
		test.command != check.Command || !directRevisionTest.MatchString(test.command):
		r.Reason = "The check is indirect, concurrent or missing its exact terminal result."
	case before.oid == "" || after.oid == "":
		r.Reason = "The child needs complete, clean Git status immediately before and after its check."
	case before.oid != after.oid:
		r.Reason = "The child's recorded commit changed during the check."
	case test.dir == "" || test.dir != check.Scope.Workdir || test.dir != before.dir ||
		test.dir != after.dir || test.dir != target.dir:
		r.Reason = "The recorded working directories differ or are missing."
	case target.oid != before.oid:
		r.Status = "different_revision"
		r.Reason = "The clean child observations and the last parent status recorded different commits."
	default:
		r.Status = "same_revision"
		r.Reason = "The clean observations recorded the same commit. This does not verify the parent's working copy."
	}
	return r
}

// Calls stay in request order. A result from a later tool cannot close an
// earlier one. Overlapping calls anywhere within the three observations
// disqualify the comparison, even if the overlapping tool finishes last.
func revisionCalls(events []observe.Event) []revisionCall {
	if !handoffIdentity(events).valid {
		return nil
	}
	var calls []revisionCall
	pending := map[string]int{}
	var session string
	var directory recordedDirectory
	var toolOffset int64 = -1
	for i := range events {
		e := &events[i]
		if e.Inherited || e.CheckpointReplay != nil && *e.CheckpointReplay ||
			e.WorkingDirectoryChanged || e.EvidenceGap != "" {
			return nil
		}
		cwd := directory.next(e)
		if e.Kind != "tool.requested" && e.Kind != "tool.result" {
			continue
		}
		if e.SessionKey == "" || session != "" && session != e.SessionKey || e.ToolCallID == "" || e.Call == nil ||
			!e.ContentCaptured || e.Source.Offset <= toolOffset {
			return nil
		}
		toolOffset, session = e.Source.Offset, e.SessionKey
		if e.Kind == "tool.requested" {
			if e.Call.Status != "pending" {
				return nil
			}
			pending[e.ToolCallID] = len(calls)
			calls = append(calls, revisionCall{index: i, req: ref(*e), dir: cwd, isolated: len(pending) == 1})
			continue
		}
		j, ok := pending[e.ToolCallID]
		if !ok || e.Call.Status != "paired" || e.Call.Request == nil || e.Call.Request.ID != events[calls[j].index].ID ||
			ref(*e.Call.Request) != calls[j].req || e.ToolName != calls[j].req.ToolName {
			return nil
		}
		delete(pending, e.ToolCallID)
		call := &calls[j]
		call.res = ref(*e)
		call.isolated = call.isolated && j == len(calls)-1
		if call.dir != "" && cwd != "" && call.dir != cwd {
			return nil
		}
		if !call.readShell(&events[call.index], e) {
			return nil
		}
	}
	if len(pending) > 0 {
		return nil
	}
	return calls
}
