package audit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/evidence"
)

func TestAuthorityAtLayeredResults(t *testing.T) {
	idx, err := NewAuthority([]Rule{
		{Tool: "shell", Layer: "user", Decision: "allow", From: 2, Until: 8},
		{Tool: "shell", Layer: "policy", Decision: "allow", From: 4, Until: 9},
		{Tool: "shell", Layer: "environment", Decision: "deny", From: 5, Until: 6},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		pos    int
		status evidence.Authority
		reason string
		env    string
	}{
		{1, evidence.AuthorityUnknown, "no_authority_evidence", "unknown"},
		{3, evidence.AuthorityNeedsConfirmation, "partial_approval", "unknown"},
		{5, evidence.AuthorityCovered, "user_and_policy_allow", "deny"},
		{6, evidence.AuthorityCovered, "user_and_policy_allow", "unknown"},
		{8, evidence.AuthorityNeedsConfirmation, "partial_approval", "unknown"},
	}
	for _, tc := range cases {
		got := idx.At("shell", tc.pos)
		if got.Status != tc.status || got.Reason != tc.reason || got.Environment != tc.env {
			t.Errorf("At(%d) = %+v", tc.pos, got)
		}
	}
}

func TestAuthorityConflictAndToolIsolation(t *testing.T) {
	idx, err := NewAuthority([]Rule{
		{Tool: "shell", Layer: "user", Decision: "allow", From: 1, Until: 5},
		{Tool: "shell", Layer: "user", Decision: "deny", From: 3, Until: 4},
		{Tool: "shell", Layer: "policy", Decision: "allow", From: 1, Until: 5},
		{Tool: "other", Layer: "user", Decision: "allow", From: 1, Until: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.At("shell", 3); got.User != "conflict" || got.Status != evidence.AuthorityConflict || got.Reason != "contradictory_rules" {
		t.Fatalf("conflict: %+v", got)
	}
	if got := idx.At("other", 3); got.Status != evidence.AuthorityNeedsConfirmation {
		t.Fatalf("tool isolation: %+v", got)
	}
}

func TestNewAuthorityRejectsInvalidRulesAndJSON(t *testing.T) {
	invalid := []Rule{{Tool: "x", Layer: "bad", Decision: "allow", From: 1, Until: 2}, {Tool: "x", Layer: "user", Decision: "allow", From: 0, Until: 2}, {Tool: "", Layer: "user", Decision: "allow", From: 1, Until: 2}}
	for _, rule := range invalid {
		if _, err := NewAuthority([]Rule{rule}); err == nil {
			t.Errorf("accepted %+v", rule)
		}
	}
	idx, err := NewAuthority([]Rule{{Tool: "x", Layer: "user", Decision: "allow", From: 1, Until: 2}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(idx.At("x", 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"user"`, `"policy"`, `"environment"`, `"status"`, `"reason"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("JSON missing %s: %s", key, b)
		}
	}
}

func TestUserApprovalCannotOverridePolicy(t *testing.T) {
	idx, err := NewAuthority([]Rule{
		{Tool: "publish", Layer: "user", Decision: "allow", From: 1, Until: 10},
		{Tool: "publish", Layer: "environment", Decision: "allow", From: 1, Until: 10},
		{Tool: "publish", Layer: "policy", Decision: "deny", From: 1, Until: 5},
		{Tool: "publish", Layer: "policy", Decision: "allow", From: 5, Until: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.At("publish", 4); got.Status != evidence.AuthorityConflict || got.Reason != "explicit_deny" || got.Environment != "allow" || got.User != "allow" {
		t.Fatal(got)
	}
	if got := idx.At("publish", 5); got.Status != evidence.AuthorityCovered {
		t.Fatal(got)
	}
	if got := idx.At("publish", 10); got.Status != evidence.AuthorityUnknown {
		t.Fatal(got)
	}
}
