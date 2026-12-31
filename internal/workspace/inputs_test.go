//go:build darwin || linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func inputIdentity(t *testing.T, dir string) *CurrentIdentity {
	t.Helper()
	_, identity, err := ScanCurrent(t.Context(), Options{Dir: dir})
	if err != nil || identity == nil {
		t.Fatalf("missing checkout: %v", err)
	}
	return identity
}

func fingerprint(t *testing.T, identity *CurrentIdentity) string {
	t.Helper()
	key, err := identity.InputFingerprint(t.Context())
	if err != nil || !strings.HasPrefix(key, "v1:") || len(key) != 67 {
		t.Fatalf("expected a private v1 fingerprint: %v", err)
	}
	return key
}

func writeInput(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestInputFingerprintSameHEAD(t *testing.T) {
	dir := repo(t, true)
	lock := filepath.Join(dir, "package-lock.json")
	writeInput(t, lock, "abc")
	writeInput(t, filepath.Join(dir, ".gitignore"), "cache\n")
	setupGit(t, dir, "add", ".")
	setupGit(t, dir, "commit", "-qm", "inputs")
	identity := inputIdentity(t, dir)
	original := fingerprint(t, identity)
	writeInput(t, filepath.Join(dir, "cache"), "ignored")
	if err := os.Chtimes(lock, time.Unix(100, 0), time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if fingerprint(t, identity) != original {
		t.Fatal("mtime or ignored output changed fingerprint")
	}
	seen := map[string]bool{original: true}
	changed := func(reason string) {
		t.Helper()
		key := fingerprint(t, identity)
		if seen[key] {
			t.Fatalf("missed %s at unchanged HEAD", reason)
		}
		seen[key] = true
	}
	writeInput(t, lock, "def")
	changed("lockfile edit")
	writeInput(t, lock, "ghi")
	changed("same-size dirty edit")
	setupGit(t, dir, "add", "package-lock.json")
	changed("stage only")
	writeInput(t, lock, "abc")
	changed("different index with original working bytes")
	if err := os.Chmod(lock, 0700); err != nil {
		t.Fatal(err)
	}
	changed("mode")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	changed("deletion")
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(nested, "line\nwith\ttab")
	writeInput(t, file, "one")
	changed("untracked file")
	writeInput(t, file, "two")
	changed("untracked bytes")
	if err := os.Rename(file, file+"2"); err != nil {
		t.Fatal(err)
	}
	changed("untracked path")
}

func TestInputFingerprintIntentToAdd(t *testing.T) {
	dir := repo(t, true)
	writeInput(t, filepath.Join(dir, "empty"), "")
	setupGit(t, dir, "add", "-N", "empty")
	identity := inputIdentity(t, dir)
	intent := fingerprint(t, identity)
	setupGit(t, dir, "add", "empty")
	if fingerprint(t, identity) == intent {
		t.Fatal("intent-to-add and staging an empty file produced the same key")
	}
}

func TestInputFingerprintIdentity(t *testing.T) {
	dir := repo(t, true)
	first := inputIdentity(t, dir)
	key := fingerprint(t, first)
	setupGit(t, dir, "switch", "-qc", "same-commit")
	if got, err := first.InputFingerprint(t.Context()); got != "" || !errors.Is(err, errInputDrift) {
		t.Fatalf("stale ref accepted: %v", err)
	}
	if fingerprint(t, inputIdentity(t, dir)) == key {
		t.Fatal("same-commit branch switch missed")
	}
	setupGit(t, dir, "switch", "-q", "main")
	// Keep the common Git directory, path, branch and HEAD. Replace just the root.
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir+".old", ".git"), filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if got, err := first.InputFingerprint(t.Context()); got != "" || !errors.Is(err, errInputDrift) {
		t.Fatalf("checkout replacement accepted: %v", err)
	}
	replacement := inputIdentity(t, dir)
	if fingerprint(t, replacement) == key {
		t.Fatal("different physical checkout got original key")
	}
	setupGit(t, dir, "commit", "--allow-empty", "-qm", "advance HEAD")
	if got, err := replacement.InputFingerprint(t.Context()); got != "" || !errors.Is(err, errInputDrift) {
		t.Fatalf("stale HEAD accepted: %v", err)
	}
}

func TestInputFingerprintRefusesIncomplete(t *testing.T) {
	dir := repo(t, true)
	file := filepath.Join(dir, "private-file")
	writeInput(t, file, "private-content")
	setupGit(t, dir, "add", "private-file")
	identity := inputIdentity(t, dir)
	reject := func(want error) {
		t.Helper()
		if got, err := identity.InputFingerprint(t.Context()); got != "" || err != want {
			t.Fatalf("want no key and fixed error %v, got %v", want, err)
		}
	}
	setupGit(t, dir, "update-index", "--assume-unchanged", "private-file")
	reject(errInputRead)
	setupGit(t, dir, "update-index", "--no-assume-unchanged", "private-file")
	if err := os.Truncate(file, maxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	reject(errInputLimit)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "external"), file); err != nil {
		t.Fatal(err)
	}
	reject(errInputRead)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(file, 0600); err != nil {
		t.Fatal(err)
	}
	reject(errInputRead)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	setupGit(t, dir, "config", "filter.private.clean", "false")
	reject(errInputRead)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := identity.InputFingerprint(ctx); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
}

func TestInputFingerprintUnstable(t *testing.T) {
	dir := repo(t, true)
	file := filepath.Join(dir, "private-file")
	writeInput(t, file, "before")
	identity := inputIdentity(t, dir)
	git := identity.git
	for _, pass := range []int{2, 3} {
		calls := 0
		identity.git = instrumented(func(ctx context.Context, d string, args ...string) ([]byte, error) {
			if args[0] == "ls-files" && args[2] == "--stage" {
				calls++
				if calls == pass {
					if pass == 2 {
						writeInput(t, file, "edited")
					} else {
						setupGit(t, dir, "add", "private-file")
					}
				}
			}
			return git.run(ctx, d, args...)
		})
		if got, err := identity.InputFingerprint(t.Context()); got != "" || !errors.Is(err, errInputDrift) || calls != pass {
			t.Fatalf("did not reject change on observation %d: %v", pass, err)
		}
	}
}

func TestInputFingerprintBadInventory(t *testing.T) {
	dir := repo(t, true)
	writeInput(t, filepath.Join(dir, "private"), "content")
	identity := inputIdentity(t, dir)
	git := identity.git
	for _, tc := range []struct {
		list string
		err  error
		want error
	}{
		{"private", nil, errInputRead},
		{"private\x00private\x00", nil, errInputRead},
		{"missing\x00", nil, errInputRead},
		{"", errOutputLimit, errInputLimit},
		{"", errors.New("private Git diagnostic"), errInputRead},
	} {
		identity.git = instrumented(func(ctx context.Context, d string, args ...string) ([]byte, error) {
			if args[0] == "ls-files" && args[2] == "--others" {
				return []byte(tc.list), tc.err
			}
			return git.run(ctx, d, args...)
		})
		if got, err := identity.InputFingerprint(t.Context()); got != "" || err != tc.want {
			t.Fatalf("expected a fixed error without a partial key, got %v", err)
		}
	}
}

func TestInputEntryRejectsUnsupported(t *testing.T) {
	oid := strings.Repeat("a", 40)
	for _, entry := range []string{
		"H 100644 " + oid + " 1\tfile", "H 120000 " + oid + " 0\tfile",
		"H 160000 " + oid + " 0\tfile", "S 100644 " + oid + " 0\tfile",
		"H 100644 " + oid + " 0\t../file", "H 100644 bad 0\tfile", "malformed",
	} {
		if _, _, ok := inputEntry(entry, true, 40); ok {
			t.Errorf("accepted %q", entry)
		}
	}
	for _, path := range []string{"", ".", "/abs", "a//b", "x/../y", "a/\xff", "nested-repo/"} {
		if _, _, ok := inputEntry(path, false, 40); ok {
			t.Errorf("accepted %q", path)
		}
	}
}
