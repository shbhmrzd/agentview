//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Exercise the installed command with separate provider stores and real Git
// metadata. Both clones have the same branch name.
func TestResumePortableProcess(t *testing.T) {
	f := newStatusFixture(t, "private-topic-marker")
	clone := filepath.Join(f.root, "second")
	// Enable file transport only while constructing the second local clone.
	cloneFixture := f
	cloneFixture.env = append(append([]string(nil), f.env...), "GIT_ALLOW_PROTOCOL=file")
	cloneFixture.gitRun(t, f.root, "clone", "--quiet", f.repo, clone)
	sessions := filepath.Join(f.root, "codex", "sessions")
	if err := os.MkdirAll(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sessions, "rollout-private-marker.jsonl")
	fixture, err := os.ReadFile("../../testdata/verify/a1_pass_then_patch.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	raw := bytes.ReplaceAll(fixture, []byte("/demo/project"), []byte(f.repo))
	if err := os.WriteFile(source, raw, 0400); err != nil {
		t.Fatal(err)
	}
	var meta struct{ Payload struct{ ID string } }
	if err := json.Unmarshal(bytes.SplitN(raw, []byte("\n"), 2)[0], &meta); err != nil || meta.Payload.ID == "" {
		t.Fatal("fixture missing native session ID")
	}
	before := snapshotStatusGitFiles(t, f.repo)
	run := func(dir string, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, append([]string{"resume"}, args...)...)
		cmd.Dir, cmd.Env = dir, append(f.env, "CODEX_HOME="+filepath.Dir(sessions))
		var diagnostics bytes.Buffer
		cmd.Stderr = &diagnostics
		out, err := cmd.Output()
		if err != nil || diagnostics.Len() != 0 {
			t.Fatalf("resume exit %v, diagnostics %q", err, diagnostics.Bytes())
		}
		for _, private := range []string{f.root, "private-topic-marker", meta.Payload.ID, "rollout-private-marker", "go test ./...", "example/project"} {
			if bytes.Contains(out, []byte(private)) {
				t.Fatalf("output exposed private marker %q", private)
			}
		}
		return out
	}
	args := []string{"--json", "--agent", "codex", "--session", meta.Payload.ID}
	if !bytes.Contains(run(f.repo), []byte("w1")) {
		t.Fatal("missing current checkout alias")
	}
	check := func(out []byte, token string) {
		t.Helper()
		if !json.Valid(out) || !bytes.Contains(out, []byte("\""+token+"\"")) {
			t.Fatalf("expected %s in %s", token, out)
		}
	}
	check(run(f.repo, args...), "content_not_authorized")
	args = append(args, "--include-content")
	check(run(f.repo, args...), "selected")
	check(run(clone, args...), "checkout_mismatch")
	if !reflect.DeepEqual(before, snapshotStatusGitFiles(t, f.repo)) {
		t.Fatal("handoff modified Git state")
	}
	after, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(after, raw) {
		t.Fatal("handoff modified source")
	}
}
