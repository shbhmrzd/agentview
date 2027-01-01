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

func runIndexCLI(t *testing.T, target any, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, args...)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", args[0], err, out)
	}
	if bytes.Contains(out, []byte(payloadCanary)) || bytes.Contains(out, []byte("call-1")) || bytes.Contains(out, []byte("digest")) {
		t.Fatal("index output included private data")
	}
	if err := json.Unmarshal(out, target); err != nil {
		t.Fatalf("%s JSON: %v\n%s", args[0], err, out)
	}
}

func TestIndexContextAcrossRestarts(t *testing.T) {
	// Repeated short-lived children need no extra exit delay under the race detector.
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	root := t.TempDir()
	path, store := filepath.Join(root, "events.jsonl"), filepath.Join(root, "private")
	run := func(target any, command string, args ...string) {
		t.Helper()
		runIndexCLI(t, target, append([]string{command, "--store", store}, args...)...)
	}
	ingest := func(parts ...[]byte) index.Report {
		t.Helper()
		if err := os.WriteFile(path, bytes.Join(parts, nil), 0600); err != nil {
			t.Fatal(err)
		}
		var r index.Report
		run(&r, "index", "--agent", "claude", "--file", path)
		return r
	}
	type match struct {
		index.Hit
		Verification string
		Context      []index.Hit
	}
	search := func(args ...string) []match {
		t.Helper()
		var result struct{ Matches []match }
		run(&result, "search", append([]string{"--verify"}, args...)...)
		return result.Matches
	}

	request, result := tool("claude", "fixture", false), tool("claude", "fixture", true)
	middle := seed("claude", "fixture")
	if r := ingest(request, middle, result[:len(result)-1]); !r.Pending || r.Indexed != 2 {
		t.Fatalf("pending tail %+v", r)
	}
	if got := search("--kind", "tool.requested", "--context", "1"); len(got) != 1 || len(got[0].Context) != 2 {
		t.Fatalf("included unfinished result %+v", got)
	}
	if r := ingest(request, middle, result); r.Pending || r.Indexed != 1 {
		t.Fatalf("resume %+v", r)
	}
	if got := search("--kind", "tool.requested"); len(got) != 1 || got[0].Context != nil {
		t.Fatalf("context should be opt-in %+v", got)
	}
	for _, filter := range [][]string{{"--kind", "tool.requested"}, {"--failures"}} {
		got := search(append(filter, "--context", "1")...)
		if len(got) != 1 || got[0].Verification != "prefix_matches" || len(got[0].Context) != 3 {
			t.Fatalf("unexpected context for %v: %+v", filter, got)
		}
		c := got[0].Context
		if c[0].Kind != "tool.requested" || c[1].Kind != "message.user" || c[2].Kind != "tool.result" ||
			!c[2].Failed || c[2].Request == nil || *c[2].Request != c[0].Position {
			t.Fatalf("missing recorded pair %+v", c)
		}
	}

	// Truncation leaves a request at exactly the same position. Reusing its
	// native ID before the next result must not create a new pair.
	if r := ingest(request); r.Reset != "source.truncated" {
		t.Fatalf("truncation %+v", r)
	}
	reused := bytes.Replace(request, []byte("native-tool"), []byte("other-tool"), 1)
	if r := ingest(request, reused, middle, result); r.Indexed != 3 {
		t.Fatalf("resume after truncation %+v", r)
	}
	got := search("--kind", "tool.requested", "--context", "1", "--archived")
	if len(got) != 3 {
		t.Fatalf("lost requests %+v", got)
	}
	for _, m := range got {
		paired := false
		for _, h := range m.Context {
			if h.Generation != m.Generation {
				t.Fatalf("cross-generation context %+v", m)
			}
			paired = paired || h.Kind == "tool.result"
		}
		if paired != (m.Generation == 1) || m.Archived != paired {
			t.Fatalf("only the archived generation has an unambiguous result %+v", m)
		}
	}
}

func TestIndexDefaultStoreAcrossShells(t *testing.T) {
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	file := filepath.Join(root, "source.jsonl")
	data := append(tool("claude", "fixture", false), tool("claude", "fixture", true)...)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(root, "custom")
	var r index.Report
	runIndexCLI(t, &r, "index", "--default-store", "--agent", "claude", "--file", file)
	runIndexCLI(t, &r, "index", "--store", custom, "--agent", "claude", "--file", file)
	search := func(want string, selector ...string) {
		t.Helper()
		var result struct {
			Matches []struct {
				Verification string
				Context      []index.Hit
			}
		}
		runIndexCLI(t, &result, append([]string{"search", "--verify", "--failures", "--context", "1"}, selector...)...)
		got := result.Matches
		if want == "" && len(got) == 0 {
			return
		}
		if len(got) != 1 || got[0].Verification != want || len(got[0].Context) != 2 {
			t.Fatalf("%q: want %q, got %+v", selector, want, got)
		}
	}
	search("prefix_matches", "--default-store")
	search("prefix_matches", "--store", filepath.Join(home, ".agentview-index"))
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	search("unavailable", "--default-store")
	var cleared struct{ Cleared bool }
	runIndexCLI(t, &cleared, "index", "--default-store", "--clear")
	if !cleared.Cleared {
		t.Fatal("clear not acknowledged")
	}
	search("", "--default-store")
	search("unavailable", "--store", custom)
}
