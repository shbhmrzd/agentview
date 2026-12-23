package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const treeRoot = `{"type":"session_meta","payload":{"id":"private-root"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"private instruction"}}
{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"a","arguments":"{\"message\":\"private review\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"a","output":"{\"agent_id\":\"private-child\"}"}}
`
const treeChild = `{"type":"session_meta","payload":{"id":"private-child","parent_thread_id":"private-root"}}
{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"a","arguments":"{\"message\":\"child assignment\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"a","output":"{\"agent_id\":\"private-leaf\"}"}}
`
const treeLeaf = `{"type":"session_meta","payload":{"id":"private-leaf","parent_thread_id":"private-child"}}
{"type":"response_item","payload":{"type":"function_call","name":"PrivatePublish","call_id":"private-request","arguments":"{\"text\":\"secret payload\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"private-request","output":"secret receipt","is_error":false}}
`

func auditTree(t *testing.T, b *reviewBundle) TreeReport {
	t.Helper()
	root, child, leaf := auditFile(t, treeRoot), auditFile(t, treeChild), auditFile(t, treeLeaf)
	read := func(path string) TreeReport {
		r, err := Tree(context.Background(), "codex", root, "private-root", []string{leaf, child}, path, false)
		if err != nil || len(r.Nodes) != 3 || len(r.Links) != 2 || len(r.Nodes[2].Calls) != 1 {
			t.Fatalf("tree %+v %v", r, err)
		}
		return r
	}
	r := read("")
	if b != nil {
		if b.Bindings == nil {
			b.Bindings = []binding{}
		}
		if b.Receipts == nil {
			b.Receipts = []receipt{}
		}
		for i := range b.Scopes {
			if b.Scopes[i].Deny == nil {
				b.Scopes[i].Deny = []string{}
			}
		}
		b.Version = 1
		b.Agent = "codex"
		b.Sources = r.Sources
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		r = read(auditFile(t, string(data)))
	}
	raw, _ := json.Marshal(r)
	for _, s := range []string{"private", "secret", "PrivatePublish", "child assignment"} {
		if strings.Contains(string(raw), s) {
			t.Fatal("sensitive metadata in report")
		}
	}
	return r
}

func TestTreeComparesAllAncestors(t *testing.T) {
	r := auditTree(t, nil)
	leaf := r.Nodes[2]
	if leaf.Source != 1 || len(leaf.Via) != 2 || leaf.Via[0] != (Position{0, 3}) || leaf.Via[1] != (Position{2, 2}) || leaf.Calls[0].Scope.Status != "unknown" || leaf.Calls[0].Service != "unobserved" {
		t.Fatal(leaf)
	}
	b := reviewBundle{Scopes: []ScopeRule{
		{Position: Position{0, 3}, Allow: []string{"spawn_agent"}, Deny: []string{"PrivatePublish"}, MaxDepth: 2},
		{Position: Position{2, 2}, Allow: []string{"PrivatePublish"}, MaxDepth: 1},
	}}
	r = auditTree(t, &b)
	c := r.Nodes[2].Calls[0]
	if r.Nodes[1].Calls[0].Scope.Status != "within_scope" || c.Scope.Reason != "explicit_deny" || c.Scope.Boundary == nil || *c.Scope.Boundary != (Position{0, 3}) || c.Decision.State != "unknown" || c.Service != "unobserved" {
		t.Fatal(r)
	}
	b.Scopes[0].Deny = nil
	b.Scopes[0].Allow = []string{"PrivatePublish"}
	c = auditTree(t, &b).Nodes[2].Calls[0]
	if c.Scope.Reason != "launch_outside_scope" || c.Blocked == nil || *c.Blocked != (Position{2, 2}) {
		t.Fatal(c)
	}
}

func TestTreeClaudeUserApprovalStaysOnLaunch(t *testing.T) {
	const root = `{"type":"assistant","sessionId":"m","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","id":"req","input":{"prompt":"review"}}]}}
{"type":"user","sessionId":"m","permissionDecision":{"source":"user_temporary","decision":"accept","grantScope":"once"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"req","content":[{"type":"text","text":"done"},{"type":"text","text":"agentId: worker"}]}]},"toolUseResult":{"agentId":"worker","status":"completed","content":[{"type":"text","text":"done"}]}}
`
	const child = `{"type":"assistant","sessionId":"m","agentId":"worker","message":{"role":"assistant","content":[{"type":"tool_use","name":"Edit","id":"req","input":{}}]}}
`
	r, err := Tree(context.Background(), "claude", auditFile(t, root), "m", []string{auditFile(t, child)}, "", false)
	if err != nil || len(r.Nodes) != 2 || r.Nodes[0].Calls[0].Decision.State != "accept" || r.Nodes[1].Calls[0].Decision.State != "unknown" || r.Nodes[1].Calls[0].Scope.Status != "unknown" {
		t.Fatalf("%+v %v", r, err)
	}
	// Even a native acknowledgement does not erase a recorded rejection.
	denied := strings.Replace(root, `"decision":"accept"`, `"decision":"reject"`, 1)
	r, err = Tree(context.Background(), "claude", auditFile(t, denied), "m", []string{auditFile(t, child)}, "", false)
	if err != nil || len(r.Nodes) != 2 || r.Nodes[1].Calls[0].Rejected == nil || *r.Nodes[1].Calls[0].Rejected != (Position{0, 1}) || r.Nodes[1].Calls[0].Decision.State != "unknown" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTreeUnlinkedAndStaleSources(t *testing.T) {
	root, child, leaf := auditFile(t, treeRoot), auditFile(t, treeChild), auditFile(t, treeLeaf)
	read := func(ctx context.Context, files []string, path string) (TreeReport, error) {
		return Tree(ctx, "codex", root, "private-root", files, path, true)
	}
	ctx := context.Background()
	r, err := read(ctx, []string{leaf}, "")
	if err != nil || len(r.Nodes) != 1 || len(r.Unlinked) != 1 || r.Unlinked[0] != 1 || r.Nodes[0].Calls[0].Assignment.Preview != "private review" {
		t.Fatal(r, err)
	}
	r, err = read(ctx, []string{child, leaf}, "")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(reviewBundle{Version: 1, Agent: "codex", Sources: r.Sources, Scopes: []ScopeRule{}, Bindings: []binding{}, Receipts: []receipt{}})
	path := auditFile(t, string(data))
	if _, err = read(ctx, []string{leaf, child}, path); err == nil {
		t.Fatal("accepted reordered sources")
	}
	if _, err = read(ctx, []string{child, auditFile(t, strings.Replace(treeLeaf, "secret receipt", "changed receipt", 1))}, path); err == nil {
		t.Fatal("accepted changed source")
	}
	if _, err = read(ctx, []string{child, child}, ""); err == nil {
		t.Fatal("accepted duplicate")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = read(canceled, []string{child}, ""); err == nil {
		t.Fatal("ignored cancellation")
	}
}
