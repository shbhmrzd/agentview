package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/audit"
)

func TestAuditCLI(t *testing.T) {
	const path = "../../examples/audit/session.jsonl"
	args := []string{"audit", "--file", path, "--policy", "../../examples/audit/policy.json"}
	invoke := func(code int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		got := run(context.Background(), args, &out, &errs)
		if got != code || code != 0 && out.Len() != 0 || code == 0 && errs.Len() != 0 {
			t.Fatalf("code %d, stdout %q, stderr %q", got, out.String(), errs.String())
		}
		both := out.String() + errs.String()
		for _, private := range []string{"synthetic output", "audit-example", path, "secret-path"} {
			if strings.Contains(both, private) {
				t.Fatalf("leaked %q", private)
			}
		}
		return both
	}
	summary := invoke(0, args...)
	for _, want := range []string{"#3–#5", "check failed", "primary request #6", "#5 · conflict", "policy deny", "result #8"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("missing %q in %q", want, summary)
		}
	}
	raw := invoke(0, append(args, "--json")...)
	var report audit.Report
	if err := json.Unmarshal([]byte(raw), &report); err != nil || len(report.Requests) != 5 || len(report.Drift) != 1 || report.Drift[0].ReturnedAt != 6 {
		t.Fatalf("%v %q", err, raw)
	}
	if strings.Contains(raw+summary, "PublishPost") {
		t.Fatal("tool name in default report")
	}
	inventory := invoke(0, "audit", "--inventory", "--agent", "claude", "--session", "audit-example", "--file", path)
	if !strings.Contains(inventory, `5 request "PublishPost"`) || !strings.Contains(inventory, "8 result for #7 passed") {
		t.Fatal(inventory)
	}
	invoke(0, "audit", "--help")
	invoke(2, append(args, "--inventory")...)
	invoke(2, "audit", "--file", path, "--policy", "secret-path")
	invoke(1, "audit", "--inventory", "--agent", "claude", "--session", "audit-example", "--file", "secret-path")
	invoke(2, "audit", "--secret-path")
}
