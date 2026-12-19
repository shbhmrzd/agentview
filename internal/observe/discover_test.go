//go:build darwin || linux

package observe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestVisitJSONLInventory(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.jsonl", "b/rollout-test.jsonl", "c.json", ".hidden.jsonl", ".hidden/rollout-test.jsonl"} {
		dirWrite(t, filepath.Join(root, name), []byte("not transcript data"), false)
	}
	if err := os.Symlink(filepath.Join(root, "a.jsonl"), filepath.Join(root, "rollout-link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "b"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "sessions")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string][]string{
		"claude": {"a.jsonl", "b/rollout-test.jsonl"},
		"codex":  {"b/rollout-test.jsonl"},
	} {
		var got []string
		err := VisitJSONL(t.Context(), agent, alias, func(path string) error {
			rel, err := filepath.Rel(resolved, path)
			got = append(got, rel)
			return err
		})
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s inventory = %v, %v, want %v", agent, got, err, want)
		}
	}
}

func TestVisitJSONLStopsOnErrorOrCancellation(t *testing.T) {
	root := t.TempDir()
	dirWrite(t, filepath.Join(root, "a.jsonl"), nil, false)
	dirWrite(t, filepath.Join(root, "b.jsonl"), nil, false)
	stop := errors.New("stop")
	calls := 0
	err := VisitJSONL(t.Context(), "claude", root, func(string) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("callback error = %v, calls = %d", err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls = 0
	err = VisitJSONL(ctx, "claude", root, func(string) error {
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation = %v, calls = %d", err, calls)
	}
	if err := VisitJSONL(ctx, "claude", root, func(string) error { return stop }); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled visit = %v", err)
	}
}

func TestVisitJSONLRejectsIncompleteInventory(t *testing.T) {
	root := t.TempDir()
	dirWrite(t, filepath.Join(root, "a.jsonl"), nil, false)
	dirWrite(t, filepath.Join(root, strings.Repeat("d/", maxDirectoryDepth+1), "b.jsonl"), nil, false)
	unexpected := func(path string) error {
		t.Fatalf("unexpected visit %s", path)
		return nil
	}
	if err := VisitJSONL(t.Context(), "claude", root, unexpected); err == nil || !strings.Contains(err.Error(), "directory.limit") {
		t.Fatalf("depth limit = %v", err)
	}
	if err := VisitJSONL(t.Context(), "codex", filepath.Join(root, "a.jsonl"), unexpected); err == nil || !strings.Contains(err.Error(), "directory.unavailable") {
		t.Fatalf("file as root = %v", err)
	}
	for _, agent := range []string{"copilot", "rovo", ""} {
		if err := VisitJSONL(t.Context(), agent, t.TempDir(), unexpected); err == nil {
			t.Fatalf("accepted unsupported provider %q", agent)
		}
	}
}

func TestVisitJSONLRechecksAncestors(t *testing.T) {
	root := t.TempDir()
	dirWrite(t, filepath.Join(root, "a.jsonl"), nil, false)
	dirWrite(t, filepath.Join(root, "b", "child.jsonl"), nil, false)
	calls := 0
	err := VisitJSONL(t.Context(), "claude", root, func(string) error {
		calls++
		// Point the original directory at the same inode through a symlink.
		// A final-file identity check alone would incorrectly accept it.
		old, moved := filepath.Join(root, "b"), filepath.Join(root, "moved")
		if err := os.Rename(old, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, old); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "symlink") || calls != 1 {
		t.Fatalf("ancestor change = %v, calls = %d", err, calls)
	}
}
