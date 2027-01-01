//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/shbhmrzd/agentview/internal/index"
)

func TestIndexFailedCommandAcrossSessions(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "private")
	run := func(mode string, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, append([]string{mode, "--store", store}, args...)...)
		out, err := cmd.CombinedOutput()
		for _, private := range []string{"go test", "TestSessionExpiry", payloadCanary, "call-example", "Investigate"} {
			if bytes.Contains(out, []byte(private)) {
				t.Fatal("search or index printed private arguments, output or native IDs")
			}
		}
		if err != nil || !json.Valid(out) {
			t.Fatalf("%s: %v, %s", mode, err, out)
		}
		return out
	}
	for _, provider := range []string{"claude", "codex"} {
		data, err := os.ReadFile("../../testdata/" + provider + ".synthetic.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		if provider == "codex" {
			data = bytes.Replace(data, []byte(`"FAIL: TestSessionExpiry"`), []byte(`{"exit_code":1,"output":"`+payloadCanary+`"}`), 1)
		}
		path := filepath.Join(dir, provider+".jsonl")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		run("index", "--agent", provider, "--file", path)
	}
	if out := run("search", "--failures"); bytes.Contains(out, []byte("command_coverage")) || bytes.Count(out, []byte(`"verification":"unchecked"`)) != 2 {
		t.Fatalf("ordinary search changed: %s", out)
	}
	check := func(command string, want, compared int, limited bool, extra ...string) {
		t.Helper()
		args := []string{"--failures", "--include-content", "--command", command, "--context", "1"}
		out := run("search", append(args, extra...)...)
		var result struct {
			Counts  index.CommandCoverage `json:"command_coverage"`
			AtLimit bool                  `json:"at_limit"`
			Matches []struct {
				index.Hit
				Verification string
				Context      []index.Hit
			}
		}
		if err := json.Unmarshal(out, &result); err != nil || result.Matches == nil || len(result.Matches) != want ||
			result.AtLimit != limited || result.Counts != (index.CommandCoverage{Candidates: compared, Compared: compared}) {
			t.Fatalf("unexpected command search %s: %v", out, err)
		}
		for _, m := range result.Matches {
			if m.Verification != "prefix_matches" || m.Request == nil || len(m.Context) < 2 || !m.Failed {
				t.Fatalf("missing verified failure context: %+v", m)
			}
		}
		if want == 2 && result.Matches[0].Provider == result.Matches[1].Provider {
			t.Fatal("expected matches from both providers")
		}
	}
	check("go test ./...", 2, 2, false)
	check("go test ./...", 1, 1, false, "--agent", "codex", "--verify")
	check("go test", 0, 2, false)
	check("go test ./... ", 0, 1, true, "--limit", "1")
}
