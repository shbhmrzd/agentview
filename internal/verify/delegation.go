package verify

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Delegation reports an observed handoff, never correctness or workspace identity.
// Parent event positions and the supplied child file number are one-based.
// A zero value means no unique link. No transcript strings enter this report.
type Delegation struct {
	Request int    `json:"request"`
	Receipt int    `json:"receipt,omitempty"`
	Child   int    `json:"child,omitempty"`
	Return  int    `json:"return,omitempty"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
}

type handoffSource struct {
	agent, scope, path             string
	session, agentID, parent, task string
	valid                          bool
}

func (s handoffSource) owner() string {
	if s.agent == "claude" {
		return s.agentID
	}
	return s.session
}

// Inspect one frozen read. Timing and project names cannot establish parentage.
func handoffIdentity(events []observe.Event) handoffSource {
	return sourceIdentity(events, false)
}

// Tree review only needs a unique native launch, not uninterrupted evidence
// of the child's work. A Claude attachment cannot itself be a native tool
// request or result. It remains a coverage gap in the reconstruction.
func sourceIdentity(events []observe.Event, launchOnly bool) handoffSource {
	if len(events) == 0 {
		return handoffSource{}
	}
	first := events[0]
	src := first.Source
	bounded := launchOnly && boundedSpawn(events)
	s := handoffSource{agent: first.Agent, scope: first.Scope, path: filepath.Clean(src.Path), valid: src.Path != "" && src.Kind == "jsonl" && src.Generation > 0}
	retain := func(field *string, value string) {
		if value == "" {
			return
		}
		if (*field != "" && *field != value) || strings.TrimSpace(value) != value {
			s.valid = false
			return
		}
		*field = value
	}
	for i := range events {
		e := &events[i]
		pos := e.Source
		hasHistory := e.ForkedFromID != "" || e.AgentContext.ForkedFromID != "" ||
			(launchOnly && (e.Inherited || e.AgentContext.HistoryStartOrdinal != nil))
		if pos.ReaderID != src.ReaderID || pos.Generation != src.Generation || pos.Kind != src.Kind || pos.Path != src.Path ||
			e.Agent != s.agent || e.Scope != s.scope || e.PartialRecord || e.ContentClipped ||
			(!bounded && hasHistory) || (launchOnly && e.CodexSpawnConflict) ||
			e.AgentContext.SubagentKind != "" || strings.HasPrefix(e.Kind, "source.") || (e.UninterpretedRecord() && !inertRecordTypes[recordType(*e)] && !(launchOnly && treeNeutral(*e))) {
			s.valid = false
		}
		if i > 0 {
			prev := events[i-1].Source
			if pos.Offset < prev.Offset || pos.Offset == prev.Offset && pos.BlockIndex <= prev.BlockIndex {
				s.valid = false
			}
		}
		if e.Inherited {
			continue
		}
		if e.Kind == "record.ignored" && strings.HasPrefix(e.NativeType, "session_meta:") {
			s.valid = false
		}
		retain(&s.session, e.SessionID)
		retain(&s.agentID, e.AgentContext.AgentID)
		retain(&s.agentID, e.NativeAgentID)
		retain(&s.parent, e.AgentContext.ParentThreadID)
		retain(&s.parent, e.ParentThreadID)
		retain(&s.task, e.AgentContext.AgentPath)
	}
	s.valid = s.valid && s.session != "" && (s.agent == "claude" || s.agent == "codex" && first.Kind == "session.metadata")
	return s
}

func (s handoffSource) directChildOf(p handoffSource) bool {
	if !s.valid || s.agent != p.agent || s.scope != p.scope || s.path == p.path || s.owner() == "" || s.owner() == p.session {
		return false
	}
	if s.agent == "codex" {
		return s.parent == p.session
	}
	// Claude often shares the session ID. For distinct IDs require the
	// provider's nested subagent layout in addition to the native agent ID.
	return s.parent == "" && (s.session == p.session || strings.HasSuffix(p.path, ".jsonl") &&
		filepath.Dir(s.path) == filepath.Join(strings.TrimSuffix(p.path, ".jsonl"), "subagents"))
}

// One owner per key. Repeated IDs anywhere in the frozen evidence invalidate
// the earlier occurrence as well. A zero lookup is absent and -1 is ambiguous.
type handoffIndex map[string]int

func (m handoffIndex) note(key string, index int) {
	if key == "" {
		return
	}
	if _, seen := m[key]; seen {
		index = -1
	}
	m[key] = index
}

func launchRequest(e *observe.Event) bool {
	if e.Inherited || e.Kind != "tool.requested" {
		return false
	}
	if e.Agent == "claude" {
		return e.ToolName == "Agent" || e.ToolName == "Task"
	}
	return e.Agent == "codex" && (e.ToolName == "spawn_agent" || e.ToolName == "functions.spawn_agent" || e.ToolName == "collaboration.spawn_agent")
}

func launchString(value json.RawMessage) string {
	var s string
	if json.Unmarshal(value, &s) != nil {
		return ""
	}
	return s
}

var nativeTaskPath = regexp.MustCompile(`^/[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)+$`)
var nativeThread = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func launchReceipt(q, r *observe.Event, launchOnly bool) bool {
	if r.ToolName != q.ToolName || r.Source.Offset <= q.Source.Offset || !q.ContentCaptured || !r.ContentCaptured ||
		q.Coordination == nil || q.Call == nil || q.Call.Status != "pending" ||
		len(r.RelatedAgentIDs) > 1 || len(r.RelatedAgentPaths) > 1 || len(r.RelatedAgentIDs)+len(r.RelatedAgentPaths) == 0 {
		return false
	}
	if q.Agent == "claude" {
		returned := r.AgentReturn != nil && (r.AgentReturn.Status == "completed" || r.AgentReturn.Status == "async_launched")
		// A structured ID can prove who was launched even when the result
		// contains several text blocks. Never use it to prove answer delivery.
		identified := launchOnly && len(r.RelatedAgentIDs) == 1 && r.ClaudeLaunchID != "" && r.ClaudeLaunchID == r.RelatedAgentIDs[0]
		return q.NativeType == "assistant" && r.NativeType == "user" && q.Coordination.Operation == q.ToolName && len(r.RelatedAgentPaths) == 0 && (returned || identified)
	}
	if q.NativeType != "response_item:function_call" || r.NativeType != "response_item:function_call_output" ||
		q.Coordination.Operation != "spawn_agent" {
		return false
	}
	raw := uniqueObject(r.Content)
	if raw == nil || raw["agent_id"] != nil && raw["agentId"] != nil {
		return false
	}
	if (raw["agent_id"] != nil || raw["agentId"] != nil) != (len(r.RelatedAgentIDs) == 1) || (raw["task_name"] != nil) != (len(r.RelatedAgentPaths) == 1) {
		return false
	}
	for key, v := range raw {
		switch key {
		case "agent_id", "agentId":
			if !nativeThread.MatchString(r.RelatedAgentIDs[0]) || launchString(v) != r.RelatedAgentIDs[0] {
				return false
			}
		case "task_name":
			if launchString(v) != r.RelatedAgentPaths[0] || !nativeTaskPath.MatchString(r.RelatedAgentPaths[0]) {
				return false
			}
		case "status":
			switch launchString(v) {
			case "launched", "running", "success", "completed":
			default:
				return false
			}
		case "success":
			if string(v) != "true" {
				return false
			}
		case "nickname":
		default:
			return false
		}
	}
	return true
}

// Exclude later work on a reused child. Without a distinct request boundary,
// neither a resumed worker's last answer nor its tests belong to a single task.
func noteAssignment(targets map[string]bool, e *observe.Event, args map[string]json.RawMessage) {
	switch baseName(e.ToolName) {
	case "followup_task", "resume_agent", "send_input":
		found := false
		for _, key := range []string{"target", "id", "agent_id", "agentId", "task_name", "recipient", "to"} {
			if ref := launchString(args[key]); strings.TrimSpace(ref) != "" {
				targets[ref] = true
				found = true
			}
		}
		if !found {
			targets[""] = true
		}
	default:
		if args["resume"] != nil {
			targets[launchString(args["resume"])] = true
		}
	}
}

type launches struct {
	requests, receipts, ids, paths handoffIndex
	messages, notifications        handoffIndex
	reassigned                     map[string]bool
}

func indexLaunches(events []observe.Event) launches {
	x := launches{
		requests: handoffIndex{}, receipts: handoffIndex{}, ids: handoffIndex{}, paths: handoffIndex{},
		messages: handoffIndex{}, notifications: handoffIndex{}, reassigned: map[string]bool{},
	}
	for i := range events {
		e := &events[i]
		if e.Inherited {
			continue
		}
		switch e.Kind {
		case "tool.requested":
			x.requests.note(e.ToolCallID, i+1)
			switch baseName(e.ToolName) {
			case "followup_task", "resume_agent", "send_input", "Agent", "Task", "spawn_agent":
				noteAssignment(x.reassigned, e, uniqueObject(e.Content))
			}
		case "tool.result":
			x.receipts.note(e.ToolCallID, i+1)
			for _, id := range e.RelatedAgentIDs {
				x.ids.note(id, i+1)
			}
			for _, path := range e.RelatedAgentPaths {
				x.paths.note(path, i+1)
			}
		case "agent.message":
			if e.Communication != nil && strings.HasPrefix(e.Content, "Message Type: FINAL_ANSWER") {
				x.messages.note(e.Communication.Author, i+1)
			}
		case "message.user":
			if e.AgentReturn != nil {
				x.notifications.note(e.AgentReturn.CallID, i+1)
			}
		}
	}
	return x
}

type childInventory struct {
	sources      []handoffSource
	byID, byPath handoffIndex
}

// Require every reference in the receipt to name the very same file.
// Even a path-only launch cannot select a duplicate native child ID.
func (inv childInventory) resolve(p handoffSource, x launches, r *observe.Event, receipt int) int {
	k := 0
	if len(r.RelatedAgentIDs) == 1 {
		k = inv.byID[r.RelatedAgentIDs[0]]
	}
	if len(r.RelatedAgentPaths) == 1 {
		byPath := inv.byPath[r.RelatedAgentPaths[0]]
		if len(r.RelatedAgentIDs) > 0 && byPath != k {
			return -1
		}
		k = byPath
	}
	if k <= 0 {
		return k
	}
	child := inv.sources[k-1]
	id, path := child.owner(), child.task
	if !child.directChildOf(p) || inv.byID[id] != k || (path != "" && inv.byPath[path] != k) ||
		(x.ids[id] != 0 && x.ids[id] != receipt) || (x.paths[path] != 0 && x.paths[path] != receipt) ||
		x.reassigned[""] || x.reassigned[id] || x.reassigned[path] || (path != "" && x.reassigned[filepath.Base(path)]) {
		return -1
	}
	return k
}

func (d *Delegation) link(parent []observe.Event, p handoffSource, x launches, inv childInventory, launchOnly bool) {
	q := &parent[d.Request-1]
	call := q.ToolCallID
	n := x.receipts[call]
	args := uniqueObject(q.Content)
	switch {
	case !p.valid || p.agentID != "" || p.parent != "":
		d.Reason = "parent_evidence_gap"
	case strings.TrimSpace(call) == "" || x.requests[call] != d.Request || n < 0:
		d.Reason = "ambiguous_call"
	case args == nil || args["resume"] != nil:
		d.Reason = "unsupported_request"
	case n == 0:
		d.Status, d.Reason = "unconfirmed", "no_receipt"
	default:
		r := &parent[n-1]
		if r.Call == nil || r.Call.Status != "paired" || r.Call.Request == nil || q.ID == "" || r.Call.Request.ID != q.ID || r.Call.Request.ToolCallID != call {
			d.Reason = "unpaired_receipt"
			return
		}
		if r.Failed() {
			d.Receipt, d.Status, d.Reason = n, "failed", "launch_failed"
			return
		}
		if !launchReceipt(q, r, launchOnly) {
			d.Reason = "unsupported_receipt"
			return
		}
		d.Receipt = n
		switch k := inv.resolve(p, x, r, n); {
		case k < 0:
			d.Reason = "child_identity_conflict"
		case k == 0:
			d.Status, d.Reason = "acknowledged", "child_not_supplied"
		default:
			d.Child, d.Status, d.Reason = k, "acknowledged", "no_matching_return"
		}
	}
}

// AnalyzeDelegations inspects only direct, recorded requests. Child numbers
// refer to caller order. We compare exact local answers, never clocks or prose.
func AnalyzeDelegations(parent []observe.Event, children [][]observe.Event) []Delegation {
	p := handoffIdentity(parent)
	x := indexLaunches(parent)
	inv := childInventory{sources: make([]handoffSource, len(children)), byID: handoffIndex{}, byPath: handoffIndex{}}
	for i, events := range children {
		child := handoffIdentity(events)
		inv.sources[i] = child
		inv.byID.note(child.owner(), i+1)
		inv.byPath.note(child.task, i+1)
	}
	rows := []Delegation{}
	for i := range parent {
		if !launchRequest(&parent[i]) {
			continue
		}
		d := Delegation{Request: i + 1, Status: "ambiguous"}
		d.link(parent, p, x, inv, false)
		if d.Child > 0 {
			d.matchReturn(parent, children[d.Child-1], p, inv.sources[d.Child-1], x)
		}
		rows = append(rows, d)
	}
	return rows
}

func (d *Delegation) matchReturn(parent, child []observe.Event, p, c handoffSource, x launches) {
	r := &parent[d.Receipt-1]
	at := d.Receipt
	text := ""
	if p.agent == "claude" {
		at = x.notifications[r.ToolCallID]
		if r.AgentReturn.Status == "completed" {
			if at != 0 {
				d.Status, d.Reason = "ambiguous", "multiple_returns"
				return
			}
			at, text = d.Receipt, r.AgentReturn.Content
		} else if at > d.Receipt {
			e := &parent[at-1]
			if e.ContentCaptured && e.AgentReturn.Status == "completed" && len(e.RelatedAgentIDs) == 1 && e.RelatedAgentIDs[0] == c.agentID {
				text = e.AgentReturn.Content
			}
		}
	} else {
		at = x.messages[c.session]
		if len(r.RelatedAgentPaths) == 1 && x.messages[c.task] != 0 {
			if at != 0 {
				at = -1
			} else {
				at = x.messages[c.task]
			}
		}
		if at > d.Receipt {
			e := &parent[at-1]
			a, b := e.Communication.Author, e.Communication.Recipient
			idMatch := a == c.session && b == p.session && nativeThread.MatchString(a) && nativeThread.MatchString(b)
			pathMatch := len(r.RelatedAgentPaths) == 1 && a == c.task && b == filepath.Dir(a) && (p.task == "" || b == p.task)
			if (idMatch || pathMatch) && e.NativeType == "response_item:agent_message" && !e.Failed() && e.ContentCaptured {
				header := "Message Type: FINAL_ANSWER\nTask name: " + b + "\nSender: " + a + "\nPayload:\n"
				if strings.HasPrefix(e.Content, header) {
					text = e.Content[len(header):]
				}
			}
		}
	}
	switch {
	case at == 0:
		d.Reason = "no_matching_return"
	case at < 0:
		d.Status, d.Reason = "ambiguous", "multiple_returns"
	case strings.TrimSpace(text) == "" || !terminalAnswer(child, text):
		d.Status, d.Reason = "ambiguous", "answer_mismatch"
	default:
		d.Status, d.Reason, d.Return = "returned", "matching_terminal_answer", at
	}
}

func terminalAnswer(events []observe.Event, text string) bool {
	last := -1
	for i := range events {
		e := &events[i]
		if e.Inherited || e.Kind == "record.ignored" || e.Kind == "usage.snapshot" || e.Kind == "turn.ended" {
			continue
		}
		if last >= 0 && events[last].Kind == "message.assistant" && events[last].Content == text {
			return false
		}
		last = i
	}
	if last < 0 {
		return false
	}
	a := &events[last]
	return a.Kind == "message.assistant" && a.ContentCaptured && !a.Failed() && a.Content == text &&
		(a.NativeType == "response_item:message" || a.NativeType == "assistant") &&
		(last == 0 || events[last-1].Source.Offset < a.Source.Offset || events[last-1].Kind == "record.ignored")
}
