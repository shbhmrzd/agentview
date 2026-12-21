//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyCurrentProcess(t *testing.T) {
	root := directoryRoot(t)
	cwd := filepath.Join(root, "checkout")
	elsewhere := filepath.Join(root, "another")
	sessions := filepath.Join(root, "codex", "sessions")
	projects := filepath.Join(root, "claude", "projects")
	for _, path := range []string{cwd, elsewhere, sessions, projects} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, fixture, oldCWD string) {
		t.Helper()
		data, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte(oldCWD), []byte(cwd)), 0400); err != nil {
			t.Fatal(err)
		}
	}
	codexFixture := "../browser/fixtures/timeline/rollout-cart.jsonl"
	claudeFixture := "../../testdata/verify/claude_basis_cached.jsonl"
	write(filepath.Join(sessions, "rollout-parent.jsonl"), codexFixture, "/demo/cart")
	write(filepath.Join(sessions, "rollout-tests.jsonl"), "../browser/fixtures/timeline/rollout-tests.jsonl", "/demo/cart")
	write(filepath.Join(projects, "claude.jsonl"), claudeFixture, "/demo/project")
	run := func(exit int, dir, agent string, env ...string) string {
		t.Helper()
		before := verifySnapshot(t, root)
		ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, "verify", "--current", "--agent", agent, "--include-content", "--json")
		cmd.Dir = dir
		cmd.Env = append([]string{"GORACE=atexit_sleep_ms=0", "HOME=" + root, "CODEX_HOME=" + filepath.Dir(sessions), "CLAUDE_CONFIG_DIR=" + filepath.Dir(projects)}, env...)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit || exit != 0 && (out.Len() != 0 || stderr.Len() == 0) {
			t.Fatalf("%s exit %d expected: %v stdout=%q stderr=%q", agent, exit, err, out.String(), stderr.String())
		}
		for _, secret := range []string{root, "TestFreeDelivery", "verify-claude", "rollout-parent", "go test ./...", "example/project", "Synthetic task", "cart"} {
			if strings.Contains(out.String()+stderr.String(), secret) {
				t.Fatalf("exposed %q", secret)
			}
		}
		if !maps.Equal(before, verifySnapshot(t, root)) {
			t.Fatal("changed local files")
		}
		return out.String()
	}
	const codex = "CODEX_THREAD_ID=cart"
	const claude = "CLAUDE_CODE_SESSION_ID=verify-claude"
	// Exactly one parent exists per provider. Never use it as a fallback.
	run(2, cwd, "codex", claude)
	run(2, cwd, "claude", codex)
	run(2, cwd, "codex", "CODEX_THREAD_ID=car")
	run(2, cwd, "codex", "CODEX_THREAD_ID=tests")
	run(2, elsewhere, "claude", claude)
	// A newer transcript from the same provider is not the current thread.
	write(filepath.Join(sessions, "rollout-other.jsonl"), "../../testdata/verify/a1_pass_then_patch.jsonl", "/demo/project")
	for _, agent := range []string{"codex", "claude"} {
		raw := run(0, cwd, agent, codex, claude)
		var report struct {
			Version int `json:"schema_version"`
			Kind    string
			Parent  struct {
				Agent  string
				Scopes []struct{ Outcome string }
			}
			Related []struct{ Relationship string }
		}
		if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Version != 1 || report.Kind != "verification_summary" || report.Parent.Agent != agent {
			t.Fatalf("wrong report %s", raw)
		}
		if agent == "codex" && (len(report.Parent.Scopes) != 1 || report.Parent.Scopes[0].Outcome != "pass" || len(report.Related) != 1 || report.Related[0].Relationship != "child") {
			t.Fatalf("incorrect worker linkage: %s", raw)
		}
		if agent == "claude" && (len(report.Parent.Scopes) != 2 || len(report.Related) != 0) {
			t.Fatalf("wrong Claude report: %s", raw)
		}
	}
	write(filepath.Join(projects, "duplicate.jsonl"), claudeFixture, "/demo/project")
	run(2, cwd, "claude", claude)
}
