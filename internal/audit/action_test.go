package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestOperationsRequireEveryAncestor(t *testing.T) {
	a, b := Position{0, 2}, Position{1, 4}
	root := ScopeRule{Position: a, Allow: []string{"Bash"}, MaxDepth: 2, Operations: []string{"github.pr.view"}}
	child := ScopeRule{Position: b, Allow: []string{"Bash"}, MaxDepth: 1, Operations: []string{"github.pr.view", "github.pr.merge"}}
	assess := func(op string) ScopeResult {
		idx, err := NewScopeIndex([]ScopeRule{root, child})
		if err != nil {
			t.Fatal(err)
		}
		return idx.assess([]Position{a, b}, "Bash", op)
	}
	if r := assess("github.pr.view"); r.Status != "within_scope" {
		t.Fatal(r)
	}
	if r := assess("github.pr.merge"); r.Status != "outside_scope" || r.Reason != "operation_not_listed" || *r.Boundary != a {
		t.Fatal(r)
	}
	if r := assess("unknown"); r.Status != "unknown" {
		t.Fatal(r)
	}
	child.Operations = nil
	if r := assess("github.pr.view"); r.Status != "unknown" || *r.Boundary != b {
		t.Fatal(r)
	}
	if r := assess("github.pr.merge"); r.Status != "outside_scope" {
		t.Fatal(r)
	}
	for _, bad := range [][]string{{"unknown"}, {"github.pr.view", "github.pr.view"}, {"github.pr.*"}} {
		child.Operations = bad
		if _, err := NewScopeIndex([]ScopeRule{child}); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestClaudeOperationFromAssistantInputOnly(t *testing.T) {
	f := auditFile(t, `{"type":"assistant","sessionId":"s","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","id":"a","input":{"command":"gh pr view 27 -R private/repo"}},{"type":"tool_use","name":"Bash","id":"b","input":{"command":"gh pr merge 27 && echo private"}}]}}
{"type":"user","sessionId":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"gh pr merge 27"}]}}
`)
	r, err := Reconstruct(context.Background(), "claude", f, "s", false)
	if err != nil || len(r.Calls) != 2 || r.Calls[0].Operation != "github.pr.view" || r.Calls[1].Operation != "unknown" {
		t.Fatalf("%+v %v", r, err)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "Bash") {
		t.Fatal("revealed raw target or tool")
	}
}
