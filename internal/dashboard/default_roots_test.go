package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func watchDefaultRoots(t *testing.T, roots ...Root) *Server {
	t.Helper()
	s, err := NewServer(Options{Roots: roots, Poll: 100 * time.Millisecond, MaxRecordBytes: observe.DefaultMaxRecordBytes}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Watch(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
			s.Close()
		case <-time.After(2 * time.Second):
			t.Fatal("observer failed to stop")
		}
	})
	return s
}

func awaitInventory(t *testing.T, s *Server, accept func(Snapshot) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if accept(s.Store.Snapshot()) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	got := s.Store.Snapshot()
	t.Fatalf("unexpected roots %+v, sources %d", got.Roots, len(got.Sessions))
}

func readySnapshots(got Snapshot, want int) bool {
	if len(got.Sessions) != want {
		return false
	}
	for _, session := range got.Sessions {
		if session.Status != "watching" || session.SnapshotRevision == "" {
			return false
		}
	}
	return true
}

func TestRovoDefaultDirectoriesAppearAfterStartup(t *testing.T) {
	home := t.TempDir()
	current := Root{Agent: "rovo", Path: filepath.Join(home, ".rovo", "sessions"), WaitForCreation: true}
	legacy := Root{Agent: "rovo", Path: filepath.Join(home, ".rovodev", "sessions"), WaitForCreation: true}
	s := watchDefaultRoots(t, current, legacy)
	awaitInventory(t, s, func(got Snapshot) bool {
		return len(got.Roots) == 2 && got.Roots[0].Status == "missing" && got.Roots[1].Status == "missing"
	})
	for i, root := range []Root{legacy, current} {
		if _, err := os.Stat(root.Path); !os.IsNotExist(err) {
			t.Fatal("observer created an absent directory")
		}
		if err := os.MkdirAll(root.Path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root.Path, "session_context.json"), []byte(rovoHistory(2)), 0600); err != nil {
			t.Fatal(err)
		}
		awaitInventory(t, s, func(got Snapshot) bool {
			return readySnapshots(got, i+1) && got.Roots[1-i].Status == "watching"
		})
		if got := s.Store.menu(time.Now(), 2); got.Status != "ready" || got.Sources != i+1 {
			t.Fatalf("missing alternate location should not degrade coverage: %+v", got)
		}
	}
}

func TestRovoCanonicalRootAlias(t *testing.T) {
	home := t.TempDir()
	current := filepath.Join(home, ".rovo")
	if err := os.MkdirAll(current, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(current, filepath.Join(home, ".rovodev")); err != nil {
		t.Skip(err)
	}
	// Both default roots resolve to the same path even if the final
	// sessions directory does not exist yet.
	first := Root{Agent: "rovo", Path: filepath.Join(current, "sessions"), WaitForCreation: true}
	second := Root{Agent: "rovo", Path: filepath.Join(home, ".rovodev", "sessions"), WaitForCreation: true}
	s := watchDefaultRoots(t, first, second)
	if len(s.options.Roots) != 1 {
		t.Fatalf("duplicate watchers: %+v", s.options.Roots)
	}
	if err := os.Mkdir(first.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first.Path, "session_context.json"), []byte(rovoHistory(1)), 0600); err != nil {
		t.Fatal(err)
	}
	awaitInventory(t, s, func(got Snapshot) bool {
		return len(got.Roots) == 1 && got.Roots[0].Status == "watching" && readySnapshots(got, 1)
	})
	if frame := s.Store.menu(time.Now(), len(s.options.Roots)); frame.Status != "ready" || frame.Sources != 1 {
		t.Fatalf("wrong frame: %+v", frame)
	}
}

func TestRovoExplicitMissingRootAndLateRedirect(t *testing.T) {
	home := t.TempDir()
	implicit := Root{Agent: "rovo", Path: filepath.Join(home, "implicit"), WaitForCreation: true}
	explicit := Root{Agent: "rovo", Path: filepath.Join(home, "explicit")}
	s := watchDefaultRoots(t, explicit, implicit)
	awaitInventory(t, s, func(got Snapshot) bool {
		status := make(map[string]string)
		for _, root := range got.Roots {
			status[filepath.Base(root.Path)] = root.Status
		}
		return status["explicit"] == "unavailable" && status["implicit"] == "missing"
	})
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "session_context.json"), []byte(rovoHistory(1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, implicit.Path); err != nil {
		t.Skip(err)
	}
	awaitInventory(t, s, func(got Snapshot) bool {
		return len(got.Roots) == 2 && got.Roots[0].Status == "unavailable" && got.Roots[1].Status == "unavailable" && len(got.Sessions) == 0
	})
}
