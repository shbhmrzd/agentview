//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the public CLI from a project directory. Each fresh invocation
// must resolve the user's choice independently, even after a second parent
// appears. The synthetic provider stores live outside the working directory.
func TestVerifyProcessDiscovery(t *testing.T) {
	root := directoryRoot(t)
	cwd := filepath.Join(root, "checkout")
	codex := filepath.Join(root, "codex-data")
	claude := filepath.Join(root, "claude-data")
	sessions := filepath.Join(codex, "sessions", "2026", "11", "14")
	projects := filepath.Join(claude, "projects", "private-project")
	for _, dir := range []string{cwd, sessions, projects} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")

	write := func(path string, body []byte) {
		t.Helper()
		if err := os.WriteFile(path, body, 0400); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"rollout-cart.jsonl", "rollout-pricing.jsonl", "rollout-tests.jsonl"} {
		data, err := os.ReadFile(filepath.Join("..", "browser", "fixtures", "timeline", name))
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(sessions, name), bytes.ReplaceAll(data, []byte("/demo/cart"), []byte(cwd)))
	}
	addClaude := func(id, dir string) {
		t.Helper()
		row, err := json.Marshal(map[string]any{"type": "user", "sessionId": id, "cwd": dir, "message": map[string]string{"content": payloadCanary}})
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(projects, id+".jsonl"), append(row, '\n'))
	}
	addClaude("outside-project", cwd+"-other")

	run := func(exit int, args ...string) string {
		t.Helper()
		before := verifySnapshot(t, root)
		ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, append([]string{"verify"}, args...)...)
		cmd.Dir = cwd
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("verify %v: expected exit %d, got %v, stderr %q", args, exit, err, stderr.String())
		}
		if !maps.Equal(before, verifySnapshot(t, root)) {
			t.Fatal("verify changed the project or provider stores")
		}
		for _, secret := range []string{payloadCanary, "TestFreeDelivery", "go test -run", "launch-pricing", "FINAL_ANSWER", "400 cent", "delivery.go", "outside-project"} {
			if strings.Contains(out.String()+stderr.String(), secret) {
				t.Fatalf("verify %v leaked %q", args, secret)
			}
		}
		if exit != 0 && (out.Len() != 0 || stderr.Len() == 0) {
			t.Fatalf("verify %v printed a report or omitted the diagnostic", args)
		}
		return out.String()
	}

	check := func(raw string) {
		t.Helper()
		type source struct {
			Agent, Relationship string
			Scopes              []struct {
				Outcome string
				Narrow  bool
			}
		}
		var result struct {
			Schema      int `json:"schema_version"`
			Kind        string
			Parent      source
			Related     []source
			Delegations []struct {
				Status        string
				Child, Return int
			}
		}
		if strings.Contains(raw, root) || strings.Contains(raw, "rollout-") {
			t.Fatal("discovery report exposed a source path")
		}
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		if result.Schema != 1 || result.Kind != "verification_summary" || result.Parent.Agent != "codex" || result.Parent.Relationship != "parent" ||
			len(result.Parent.Scopes) != 1 || result.Parent.Scopes[0].Outcome != "pass" || !result.Parent.Scopes[0].Narrow {
			t.Fatalf("missing narrow parent pass: %s", raw)
		}
		// In lexical file order, pricing returned an answer. Tests reported a
		// failure in its own transcript, with only a launch receipt in the parent.
		if len(result.Related) != 2 || len(result.Delegations) != 2 ||
			result.Delegations[0].Child != 1 || result.Delegations[0].Status != "returned" || result.Delegations[0].Return == 0 ||
			result.Delegations[1].Child != 2 || result.Delegations[1].Status != "acknowledged" || result.Delegations[1].Return != 0 ||
			result.Related[0].Relationship != "child" || len(result.Related[0].Scopes) != 0 || result.Related[1].Relationship != "child" ||
			len(result.Related[1].Scopes) != 1 || result.Related[1].Scopes[0].Outcome != "fail" {
			t.Fatalf("child evidence or results were conflated: %s", raw)
		}
	}

	check(run(0, "--include-content", "--json"))
	addClaude("another-parent", cwd)
	candidates := run(0)
	if !strings.Contains(candidates, "cart") || !strings.Contains(candidates, "another-parent") ||
		strings.Contains(candidates, "pricing") || strings.Contains(candidates, "go test") {
		t.Fatalf("expected only parent candidates without content opt-in: %s", candidates)
	}
	run(2, "--include-content", "--json")
	run(2, "--include-content", "--json", "--session", "car")
	check(run(0, "--include-content", "--json", "--session", "cart"))
}

func verifySnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			contents[path] = "directory"
			return nil
		}
		if !d.Type().IsRegular() {
			t.Fatalf("unexpected non-regular file in private workspace: %s", path)
		}
		b, err := os.ReadFile(path)
		contents[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return contents
}
