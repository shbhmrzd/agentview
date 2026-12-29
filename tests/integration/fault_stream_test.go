//go:build integration && (darwin || linux)

package integration_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

type fact struct {
	at, kind, request, outcome string
}

func checkFacts(t *testing.T, stage string, want, got []fact) {
	t.Helper()
	expected := make(map[string]fact)
	seen := make(map[string]bool)
	var lost, duplicate, unexpected, wrong, linked, missed, required, unknown, observed, changed int
	for _, w := range want {
		if _, ok := expected[w.at]; ok {
			t.Fatalf("duplicate expected position %s", w.at)
		}
		expected[w.at] = w
		if w.request != "" {
			required++
		}
		if w.outcome == "unknown" {
			unknown++
		}
	}
	for _, g := range got {
		if g.request != "" {
			linked++
			if seen[g.at] || g.request != expected[g.at].request {
				wrong++
			}
		}
		if seen[g.at] {
			duplicate++
			continue
		}
		seen[g.at] = true
		w, ok := expected[g.at]
		if !ok {
			unexpected++
			continue
		}
		if w.kind != g.kind || w.outcome != g.outcome {
			changed++
		}
		if g.outcome == "unknown" && w.outcome == "unknown" {
			observed++
		}
		if w.request != "" && g.request != w.request {
			missed++
		}
	}
	for at, w := range expected {
		if !seen[at] {
			lost++
			if w.request != "" {
				missed++
			}
		}
	}
	t.Logf("%s lost=%d/%d duplicated=%d/%d unexpected=%d/%d mismatched=%d/%d incorrect_links=%d/%d missed_links=%d/%d explicit_unknowns=%d/%d",
		stage, lost, len(want), duplicate, len(got), unexpected, len(got), changed, len(want), wrong, linked, missed, required, observed, unknown)
	if lost+duplicate+unexpected+changed+wrong+missed != 0 {
		t.Fatalf("%s expected %v, got %v", stage, want, got)
	}
}

// The expected request occurrence is taken from the independently witnessed
// request, never from a result. Only the fixture decides which links may exist.
func streamFact(t *testing.T, row event, position string, children ...string) fact {
	t.Helper()
	var e observe.Event
	if err := json.Unmarshal(row.Raw, &e); err != nil || e.Call == nil || !slices.Equal(e.RelatedAgentIDs, children) {
		t.Fatalf("%s expected correlation and child links %v, got %v (%v)", position, children, e.RelatedAgentIDs, err)
	}
	f := fact{at: position, kind: e.Call.Status}
	if e.Call.Request != nil {
		f.request = e.Call.Request.ID
	}
	if e.Outcome != nil {
		f.outcome = e.Outcome.Status
	}
	return f
}

func testHandoff(t *testing.T, seed int64, order []string) {
	root := directoryRoot(t)
	v := directoryViewer(t, "codex", root, "all")
	v.next(t, "directory.ready")
	call := fmt.Sprintf("shared-%d", seed)
	writers := map[string]*fixtureWriter{}
	requests := map[string]string{}
	var got []fact
	for _, role := range order {
		w := startFixtureWriter(t, filepath.Join(root, "rollout-"+role+".jsonl"))
		writers[role] = w
		// Establish each subscription before publishing that source's first row.
		v.next(t, "source.discovered")
		if e := v.next(t, "source.ready"); e.Source.Path != w.path {
			t.Fatal("unexpected discovery order")
		}
		metadata := map[string]string{"id": role, "session_id": "parent"}
		name := "spawn_agent"
		if role == "child" {
			name = "read_file"
			metadata["parent_thread_id"] = "parent"
		}
		w.send(t, "append", jsonLine(map[string]any{"type": "session_meta", "payload": metadata}))
		var identity observe.Event
		if err := json.Unmarshal(v.next(t, "session.metadata").Raw, &identity); err != nil || identity.SessionID != role || identity.AgentContext.ParentThreadID != metadata["parent_thread_id"] {
			t.Fatalf("unexpected ancestry for %s", role)
		}
		w.send(t, "append", jsonLine(map[string]any{"type": "response_item", "payload": map[string]string{"type": "function_call", "name": name, "call_id": call, "arguments": "{}"}}))
		req := v.next(t, "tool.requested")
		if req.Source.Path != w.path || req.SessionID != role || req.ToolCallID != call {
			t.Fatalf("wrong request source for %s", role)
		}
		requests[role] = req.ID
		got = append(got, streamFact(t, req, role+"/request"))
	}
	if requests["parent"] == requests["child"] {
		t.Fatal("shared call ID collapsed distinct requests")
	}

	// Child finishes before the parent's spawn receipt arrives. Redelivery
	// produces a second physical event, never a second spawn or a new pairing.
	seen := map[string]bool{}
	for _, step := range []struct {
		role, label, output string
		children            []string
	}{
		{"child", "child/result", "done", nil},
		{"parent", "parent/result", `{"agent_id":"child"}`, []string{"child"}},
		{"parent", "duplicate/result", `{"agent_id":"child"}`, nil},
	} {
		w := writers[step.role]
		offset := int64(len(w.expected))
		w.send(t, "append", jsonLine(map[string]any{"type": "response_item", "payload": map[string]string{
			"type": "function_call_output", "call_id": call, "output": step.output,
		}}))
		e := v.next(t, "tool.result")
		if e.Source.Path != w.path || e.ToolCallID != call || e.SessionID != step.role || e.Source.Offset != offset || seen[e.ID] {
			t.Fatal("wrong or duplicate result occurrence", step.label)
		}
		seen[e.ID] = true
		got = append(got, streamFact(t, e, step.label, step.children...))
	}
	v.stop(t, os.Interrupt)
	for _, w := range writers {
		w.assertUnchanged(t)
	}
	checkFacts(t, "delayed return", []fact{
		{"parent/request", "pending", "", ""}, {"child/request", "pending", "", ""},
		{"child/result", "paired", requests["child"], "unknown"},
		{"parent/result", "paired", requests["parent"], "unknown"},
		{"duplicate/result", "duplicate_result", "", "unknown"},
	}, got)
}

func testPrunedSnapshot(t *testing.T, seed int64) {
	session := fmt.Sprintf("pruned-%d", seed)
	w := startFixtureWriter(t, "session_context.json")
	request := map[string]any{"kind": "response", "parts": []any{map[string]any{"part_kind": "tool-call", "tool_name": "bash", "tool_call_id": "same", "args": map[string]any{"command": payloadCanary}}}}
	result := map[string]any{"kind": "request", "parts": []any{map[string]any{"part_kind": "tool-return", "tool_name": "bash", "tool_call_id": "same", "content": payloadCanary}}}
	// A pending request disappears. Its delayed return may only pair once a
	// matching request is actually present alongside it in a new revision.
	var v *viewer
	var got []fact
	var first, current string
	for i, history := range [][]any{{request}, {result}, {request, result}} {
		doc := jsonLine(map[string]any{"id": session, "message_history": history})
		w.send(t, "snapshot", doc)
		if v == nil {
			v = startViewer(t, "rovo", w.path, false)
		}
		boundary := nextSnapshot(t, v, "snapshot.updated", w.path, session, digest(doc), int64(i))
		assertSnapshotProvenance(t, boundary, w.path, session, digest(doc), int64(i+1))
		for j := range history {
			e := v.nextEvent(t)
			assertSnapshotProvenance(t, e, w.path, session, digest(doc), int64(i+1))
			if e.Source.ItemIndex == nil || e.ToolCallID != "same" || e.ContentCaptured {
				t.Fatalf("bad projection at revision %d, part %d", i+1, j)
			}
			if e.Kind == "tool.requested" {
				if i == 0 {
					first = e.ID
				}
				if i == 2 {
					current = e.ID
				}
			} else if e.Kind != "tool.result" {
				t.Fatalf("unexpected projection %s", e.Kind)
			}
			got = append(got, streamFact(t, e, fmt.Sprintf("%d.%d", i+1, *e.Source.ItemIndex)))
		}
	}
	v.stop(t, os.Interrupt)
	w.assertUnchanged(t)
	if first == "" || current == "" || first == current {
		t.Fatal("lost revision-local request identity")
	}
	checkFacts(t, "pruned history", []fact{
		{"1.0", "pending", "", ""}, {"2.0", "missing", "", "unknown"},
		{"3.0", "pending", "", ""}, {"3.1", "paired", current, "unknown"},
	}, got)
}
