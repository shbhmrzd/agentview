//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVerificationPolicy(t *testing.T) {
	file := func(name string) string { return filepath.Join("../../examples/policy", name) }
	type report struct {
		Verdict  string
		Issues   []string
		Changes  []struct{ Signals []string }
		Evidence struct {
			Linked   bool
			Passed   int
			Required int
		}
	}
	call := func(code int, dir, receipt, rev string) report {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, "policy", "--baseline", file("before"), "--candidate", file(dir), "--contract", file("contract.json"), "--receipt", file(receipt), "--revision", rev, "--json", "--require-match")
		var output, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &errs
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || (err == nil) != (code == 0) || errs.Len() > 0 {
			t.Fatalf("want %d: %v %s %s", code, err, output.String(), errs.String())
		}
		var r report
		if err := json.Unmarshal(output.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"ci.yml", "api-rate-limit", "integration", "Makefile", "pytest.ini", "demo-42", "--ignore"} {
			if strings.Contains(output.String(), s) {
				t.Fatal("private content in default report")
			}
		}
		return r
	}
	weakened := call(3, "after", "receipt.json", "demo-42")
	if !weakened.Evidence.Linked || weakened.Evidence.Passed != 1 || weakened.Evidence.Required != 2 || weakened.Verdict != "review_required" {
		t.Fatal(weakened)
	}
	for _, issue := range []string{"policy_files_changed", "coverage_below_minimum", "requirement_removed", "check_missing"} {
		if !slices.Contains(weakened.Issues, issue) {
			t.Fatal(weakened)
		}
	}
	var signals []string
	for _, c := range weakened.Changes {
		signals = append(signals, c.Signals...)
	}
	for _, signal := range []string{"workflow_job_removed", "workflow_failure_policy_changed", "pytest_addopts_skip_added", "coverage_floor_lowered"} {
		if !slices.Contains(signals, signal) {
			t.Fatal(signals)
		}
	}
	matching := call(0, "before", "unchanged.json", "demo-42")
	if !matching.Evidence.Linked || matching.Evidence.Passed != 2 || matching.Verdict != "no_findings" {
		t.Fatal(matching)
	}
	for _, r := range []report{call(3, "before", "unchanged.json", "other"), call(3, "after", "unchanged.json", "demo-42")} {
		if r.Evidence.Linked || r.Evidence.Passed != 0 {
			t.Fatal("credited unrelated evidence")
		}
	}
}
