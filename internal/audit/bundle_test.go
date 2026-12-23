package audit

import (
	"strings"
	"testing"
)

func TestImportedOutcomeRequiresExactOperation(t *testing.T) {
	key := operation{Service: "demo", Operation: "private-op", Principal: "worker", Account: "demo-account", Resource: "document", Effect: "publish"}
	b := reviewBundle{
		Scopes:   []ScopeRule{},
		Bindings: []binding{{Position: Position{1, 2}, CallID: "private-request", operation: key}},
		Receipts: []receipt{{operation: key, Result: "changed"}},
	}
	c := auditTree(t, &b).Nodes[2].Calls[0]
	if c.Service != "reported_changed" || c.Scope.Status != "unknown" || c.Decision.State != "unknown" {
		t.Fatal(c)
	}
	b.Receipts[0].Principal = "another"
	if got := auditTree(t, &b).Nodes[2].Calls[0].Service; got != "identity_mismatch" {
		t.Fatal(got)
	}
	b.Receipts = nil
	if got := auditTree(t, &b).Nodes[2].Calls[0].Service; got != "missing_receipt" {
		t.Fatal(got)
	}
}
func TestBundleRejectsMisbinding(t *testing.T) {
	loc := Position{1, 2}
	op := operation{"demo", "id", "worker", "tenant", "page", "publish"}
	bind := binding{loc, "call", op}
	rec := receipt{op, "changed"}
	for _, b := range []reviewBundle{
		{Bindings: []binding{{loc, "other", op}}},
		{Bindings: []binding{bind, bind}},
		{Bindings: []binding{bind}, Receipts: []receipt{rec, rec}},
		{Bindings: []binding{bind}, Receipts: []receipt{{op, "private-fake"}}},
		{Receipts: []receipt{rec}},
		{Scopes: []ScopeRule{{Position: loc, Allow: []string{"Read"}, MaxDepth: 1}}},
	} {
		if _, _, err := b.evaluate("codex", nil, nil, map[Position]string{loc: "call"}); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid bundle accepted or exposed data")
		}
	}
}

func TestBundleStrictInput(t *testing.T) {
	for _, raw := range []string{
		`{"version":1,"sources":["a","b"],"scopes":[{"request":2,"allow":["read"],"max_depth":1}]}`,
		`{"version":1,"sources":["a","b"],"scopes":[],"Scopes":[]}`,
		`{"version":1,"sources":["a","b"],"scopes":[],"scopes":[]}`,
		`{"version":1,"sources":["a","b"],"extra":"private"}`,
		`{"version":1,"sources":["a","b"]}{}`,
		`{"version":1,"sources":["a","b"],"scopes":null}`,
		strings.Repeat(" ", maxPolicyBytes+1),
	} {
		if _, err := readBundle(auditFile(t, raw)); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("malformed input accepted or disclosed")
		}
	}
}
