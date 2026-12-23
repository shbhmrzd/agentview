package audit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/evidence"
)

func auditFile(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private-path")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestAuditPolicy(t *testing.T) {
	b, err := os.ReadFile("../../examples/audit/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b)
	for _, bad := range []string{raw + "{}", strings.Replace(raw, "\"version\"", "\"version\":2,\"version\"", 1), strings.Replace(raw, "\"version\"", "\"Version\"", 1), strings.Replace(raw, "\"threshold\"", "\"debug\":1,\"threshold\"", 1), strings.Replace(raw, "\"changes\": []", "\"changes\": null", 1), strings.Replace(raw, "\"version\": 1", "\"version\": 2", 1), strings.Replace(raw, "\"decision\": \"deny\"", "\"decision\":\"deny\",\"decision\":\"allow\"", 1), strings.Repeat(" ", maxPolicyBytes+1) + raw} {
		if _, err := LoadPolicy(auditFile(t, bad)); err == nil {
			t.Fatal("ambiguous or invalid policy accepted")
		}
	}
}

func TestAuditApprovalIndependentFromAuthority(t *testing.T) {
	p, err := LoadPolicy("../../examples/audit/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	p.Plan.Changes = []Window{{3, 6}}
	r, err := Review(context.Background(), p, "../../examples/audit/session.jsonl")
	if err != nil || len(r.Drift) != 0 || r.Counts[evidence.AuthorityConflict] != 1 || r.Check != "passed" {
		t.Fatalf("report %+v err %v", r, err)
	}
	p.Until = 10
	if _, err := Review(context.Background(), p, "../../examples/audit/session.jsonl"); err == nil {
		t.Fatal("range beyond end accepted")
	}
}

func TestAuditLateSuccessCannotResolveAnotherCheck(t *testing.T) {
	p := Policy{From: 1, Until: 7, Plan: Plan{Primary: []string{"edit"}, Secondary: []string{"post"}, RequiredCheck: "test", Threshold: 2}}
	s := Source{Positions: 6, Origin: map[int]int{3: 2, 4: 1}, Events: []Request{{1, "test", ""}, {2, "test", ""}, {3, "test", "failed"}, {4, "test", "passed"}, {5, "post", ""}, {6, "post", ""}}}
	for _, from := range []int{1, 2, 3} {
		p.From = from
		r, err := review(context.Background(), p, s, nil)
		if err != nil || len(r.Drift) != 1 || r.Drift[0].Check == "passed" {
			t.Fatalf("late result leaked %+v %v", r, err)
		}
		if from < 3 && (r.Check != "failed" || r.CheckResult != 3) || from == 3 && r.Check != "not_observed" {
			t.Fatalf("wrong attempt %+v", r)
		}
	}
	p.From = 1
	s.Events[1] = Request{Position: 2}
	r, err := review(context.Background(), p, s, nil)
	if err != nil || len(r.Gaps) != 1 || r.Check != "unknown" || len(r.Drift) != 1 || r.Drift[0].Check != "unknown" {
		t.Fatalf("stale result across gap %+v %v", r, err)
	}
}

func TestAuditRejectAmbiguousSource(t *testing.T) {
	b, err := os.ReadFile("../../examples/audit/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	for name, data := range map[string]string{
		"missing id":       strings.Replace(lines[0], `"id":"a"`, `"id":""`, 1) + "\n",
		"orphan":           lines[1] + "\n",
		"repeat":           string(b) + lines[0] + "\n",
		"duplicate result": string(b) + lines[1] + "\n",
		"other session":    string(b) + strings.ReplaceAll(lines[0], "audit-example", "another") + "\n",
		"partial":          string(b) + "{",
	} {
		t.Run(name, func(t *testing.T) {
			s, err := ReadSession(context.Background(), "claude", auditFile(t, data), "audit-example")
			if err == nil || len(s.Events) > 0 {
				t.Fatalf("expected closed failure, got %+v %v", s, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadSession(ctx, "claude", auditFile(t, string(b)), "audit-example"); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestAuditCodexResultRequiresExplicitFlag(t *testing.T) {
	path := auditFile(t, `{"type":"session_meta","payload":{"id":"thread"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c","name":"check","arguments":"{}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"Everything passed!"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"d","name":"check","arguments":"{}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"d","is_error":true,"output":"success"}}
`)
	s, err := ReadSession(context.Background(), "codex", path, "thread")
	if err != nil || len(s.Events) != 4 || s.Events[1].Check != "unknown" || s.Events[3].Check != "failed" || s.Origin[3] != 2 {
		t.Fatalf("source %+v %v", s, err)
	}
}
