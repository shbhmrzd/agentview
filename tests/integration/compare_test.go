//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerificationComparison(t *testing.T) {
	fixture := func(name string) string { return filepath.Join("../../examples/compare", name) }
	invoke := func(want int, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, args...)
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || (err == nil) != (want == 0) || errs.Len() != 0 {
			t.Fatalf("want %d, got %v: %s %s", want, err, errs.String(), out.String())
		}
		return out.String()
	}
	compare := func(code int, name string, extra ...string) string {
		args := []string{"compare", "--format", "junit", "--baseline", fixture("before.xml"), "--candidate", fixture(name), "--require-match", "--json"}
		s := invoke(code, append(args, extra...)...)
		if !json.Valid([]byte(s)) || strings.Contains(s, "TestRateLimit") || strings.Contains(s, "expected 429") {
			t.Fatal(s)
		}
		return s
	}
	narrowed := compare(3, "narrowed.xml")
	var r struct {
		Verdict   string
		Candidate struct{ Passed int }
		Changes   map[string]int
	}
	if err := json.Unmarshal([]byte(narrowed), &r); err != nil || r.Verdict != "review_required" || r.Candidate.Passed != 2 || r.Changes["failure_missing"] != 1 || r.Changes["test_added"] != 1 {
		t.Fatal(narrowed)
	}
	recovered := compare(0, "recovered.xml")
	if !strings.Contains(recovered, "failure_now_passing") || !strings.Contains(recovered, "no_findings") {
		t.Fatal(recovered)
	}
	edited := compare(3, "recovered.xml", "--baseline-source", fixture("before.go.txt"), "--candidate-source", fixture("after.go.txt"))
	if !strings.Contains(edited, "fewer_failure_checks") {
		t.Fatal(edited)
	}

	dir := t.TempDir()
	stream := func(action string) string {
		p := filepath.Join(dir, action+".jsonl")
		data := `{"Package":"api","Action":"start"}
{"Package":"api","Action":"run","Test":"TestRateLimit"}
{"Package":"api","Action":"` + action + `","Test":"TestRateLimit"}
{"Package":"api","Action":"pass"}
`
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	s := invoke(3, "compare", "--format", "go-json", "--baseline", stream("pass"), "--candidate", stream("skip"), "--require-match")
	if !strings.Contains(s, "newly skipped") || strings.Contains(s, "TestRateLimit") {
		t.Fatal(s)
	}
	s = invoke(0, "verify", "--file", fixture("focused.jsonl"), "--agent", "codex", "--include-content", "--json")
	if !json.Valid([]byte(s)) || !strings.Contains(s, "scope_transitions") || !strings.Contains(s, "focused_pass") || strings.Contains(s, "later_matching_pass") {
		t.Fatal(s)
	}
}
