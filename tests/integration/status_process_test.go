//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/workspace"
)

type statusFixture struct {
	git, root, repo string
	env             []string
}

func newStatusFixture(t *testing.T, branch string) statusFixture {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("status process tests require Git")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	// AgentView drops inherited Git config overrides. Isolate the disposable
	// fixtures from host system config inside their test-only Git launcher.
	launcher := "#!/bin/sh\nexport GIT_CONFIG_NOSYSTEM=1\nexec '" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(launcher), 0700); err != nil {
		t.Fatal(err)
	}
	f := statusFixture{git: git, root: root, repo: filepath.Join(root, "primary"), env: statusGitEnv(home, bin+":"+filepath.Dir(git)+":/usr/bin:/bin")}
	ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
	defer cancel()
	probe := exec.CommandContext(ctx, git, "--no-lazy-fetch", "--version")
	probe.Dir, probe.Env = root, f.env
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("status process tests require Git with --no-lazy-fetch: %v: %s", err, out)
	}
	f.gitRun(t, root, "init", "--quiet", "--initial-branch="+branch, f.repo)
	statusFixtureWrite(t, filepath.Join(f.repo, "fixture-tracked"), "before changes\n")
	statusFixtureWrite(t, filepath.Join(f.repo, "fixture-deleted"), "before deletion\n")
	f.gitRun(t, f.repo, "add", "--", ".")
	f.gitRun(t, f.repo, "commit", "--quiet", "-m", "initial")
	return f
}

func statusGitEnv(home, path string) []string {
	return []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "PATH=" + path,
		"GORACE=atexit_sleep_ms=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
}

func (f statusFixture) gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
	defer cancel()
	// Keep fixture setup from scheduling background maintenance during
	// the before/after metadata snapshots.
	cmd := exec.CommandContext(ctx, f.git, append([]string{"-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)...)
	cmd.Dir, cmd.Env = dir, f.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture git %s: %v: %s", args[0], err, out)
	}
}

func statusFixtureWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func invokeStatusProcess(t *testing.T, f statusFixture, dir string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, append([]string{"status"}, args...)...)
	cmd.Dir, cmd.Env = dir, f.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("status process: %v, stderr %q", err, &stderr)
	}
	return out
}

func decodeStatusProcess(t *testing.T, out []byte) workspace.Report {
	t.Helper()
	var report workspace.Report
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out)
	}
	if report.Kind != "workspace_status" || report.SchemaVersion != 1 || report.ObservedAt.IsZero() || report.ObservedAt.Location() != time.UTC || report.Total != len(report.Worktrees) {
		t.Fatalf("unexpected report envelope: %+v", report)
	}
	for i, row := range report.Worktrees {
		if row.Key != fmt.Sprintf("w%d", i+1) || row.Current != (i == 0) || row.Gaps == nil {
			t.Fatalf("unexpected row at position %d: %+v", i, row)
		}
	}
	return report
}

type statusFileSnapshot struct {
	modified time.Time
	mode     fs.FileMode
	digest   [sha256.Size]byte
}

func snapshotStatusGitFiles(t *testing.T, repo string) map[string]statusFileSnapshot {
	t.Helper()
	snapshot := make(map[string]statusFileSnapshot)
	err := filepath.WalkDir(filepath.Join(repo, ".git"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snapshot[path] = statusFileSnapshot{info.ModTime(), info.Mode(), sha256.Sum256(data)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestStatusFingerprintProcess(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "main")
	path := filepath.Join(f.repo, "private-lockfile")
	statusFixtureWrite(t, path, "private-input")
	before := snapshotStatusGitFiles(t, f.repo)
	ordinary := invokeStatusProcess(t, f, f.repo, "--json")
	if bytes.Contains(ordinary, []byte("input_fingerprint")) {
		t.Fatal("fingerprint must be opt-in")
	}
	out := invokeStatusProcess(t, f, f.repo, "--json", "--fingerprint")
	key := decodeStatusProcess(t, out).InputFingerprint
	text := invokeStatusProcess(t, f, f.root, "--repo", f.repo, "--fingerprint")
	if !strings.HasPrefix(key, "v1:") || !bytes.Contains(text, []byte(key)) {
		t.Fatal("missing or inconsistent text and JSON keys")
	}
	for _, private := range []string{f.root, "private-lockfile", "private-input"} {
		if bytes.Contains(out, []byte(private)) || bytes.Contains(text, []byte(private)) {
			t.Fatal("fingerprint revealed private inputs")
		}
	}
	statusFixtureWrite(t, path, "changed-input")
	changed := invokeStatusProcess(t, f, f.repo, "--fingerprint", "--json")
	if next := decodeStatusProcess(t, changed).InputFingerprint; next == "" || key == next {
		t.Fatal("untracked same-size edit missed")
	}
	if !reflect.DeepEqual(before, snapshotStatusGitFiles(t, f.repo)) {
		t.Fatal("fingerprinting wrote Git metadata")
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, "status", "--fingerprint", "--json")
	cmd.Dir, cmd.Env = f.repo, f.env
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	stdout, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(stdout) != 0 ||
		!strings.Contains(diagnostic.String(), "incomplete") || strings.Contains(diagnostic.String(), "private") ||
		strings.Contains(diagnostic.String(), f.root) {
		t.Fatalf("expected private failure without partial JSON: %v %q %q", err, stdout, &diagnostic)
	}
	decodeStatusProcess(t, invokeStatusProcess(t, f, f.repo, "--json"))
}

func TestStatusLinkedPartialAndRedacted(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "main")
	linked := filepath.Join(f.root, "link with space\nand\x1bcontrol")
	stale := filepath.Join(f.root, "removed sibling")
	detached := filepath.Join(f.root, "detached sibling")
	f.gitRun(t, f.repo, "worktree", "add", "--quiet", "-b", "linked", linked)
	f.gitRun(t, f.repo, "worktree", "add", "--quiet", "-b", "stale", stale)
	f.gitRun(t, f.repo, "worktree", "add", "--quiet", "--detach", detached, "HEAD")
	f.gitRun(t, f.repo, "worktree", "lock", "--reason", "fixture-lock\nreason", detached)
	if err := os.RemoveAll(stale); err != nil {
		t.Fatal(err)
	}
	// An unrelated checkout beside the linked worktrees must be ignored.
	f.gitRun(t, f.root, "init", "--quiet", filepath.Join(f.root, "unrelated checkout"))
	statusFixtureWrite(t, filepath.Join(linked, "fixture-tracked"), "staged\n")
	f.gitRun(t, linked, "add", "--", "fixture-tracked")
	statusFixtureWrite(t, filepath.Join(linked, "fixture-tracked"), "staged and unstaged\n")
	if err := os.Remove(filepath.Join(linked, "fixture-deleted")); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(linked, "fixture-untracked-directory")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	statusFixtureWrite(t, filepath.Join(nested, "fixture-filename\n\x1b"), "fixture-content\n")
	statusFixtureWrite(t, filepath.Join(nested, "second"), "also untracked\n")

	// A configured fsmonitor would make status unreliable if invoked.
	hook := filepath.Join(f.root, "fsmonitor")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf 'fixture-monitor-ran\\n' >&2\nexit 97\n"), 0700); err != nil {
		t.Fatal(err)
	}
	f.gitRun(t, f.repo, "config", "--local", "core.fsmonitor", hook)
	before := snapshotStatusGitFiles(t, f.repo)

	out := invokeStatusProcess(t, f, nested, "--json")
	for _, private := range []string{f.root, "fixture-filename", "fixture-untracked-directory", "fixture-content", "fixture-lock", "fixture-monitor-ran"} {
		if bytes.Contains(out, []byte(private)) {
			t.Fatalf("default output leaked %q", private)
		}
	}
	report := decodeStatusProcess(t, out)
	if report.Coverage != "partial" || report.Total != 4 || report.Base.Ref == nil || *report.Base.Ref != "refs/heads/main" {
		t.Fatalf("unexpected reported coverage: %+v", report)
	}
	current, missing, quietDetached := report.Worktrees[0], report.Worktrees[1], report.Worktrees[2]
	wantChanges := workspace.Changes{Staged: 1, Unstaged: 2, UntrackedEntries: 1}
	if current.Branch == nil || *current.Branch != "linked" || current.Changes == nil || *current.Changes != wantChanges || current.Action != "review_changes" {
		t.Fatalf("unexpected current row: %+v", current)
	}
	if missing.State != "unknown" || missing.Changes != nil || !missing.Prunable || !reflect.DeepEqual(missing.Gaps, []string{"prunable"}) {
		t.Fatalf("missing row reported with confidence: %+v", missing)
	}
	if quietDetached.Head != "detached" || quietDetached.Branch != nil || !quietDetached.Locked || quietDetached.State != "clean" || len(quietDetached.Gaps) != 0 {
		t.Fatalf("unexpected detached row: %+v", quietDetached)
	}
	for _, row := range report.Worktrees {
		if row.Path != nil {
			t.Fatalf("opt-out path present on %s", row.Key)
		}
	}

	paths := decodeStatusProcess(t, invokeStatusProcess(t, f, f.root, "--repo", nested, "--base=refs/heads/main", "--json", "--paths"))
	if paths.Worktrees[0].Path == nil || *paths.Worktrees[0].Path != linked {
		t.Fatalf("opt-in path missing from %s", paths.Worktrees[0].Key)
	}
	report.ObservedAt, paths.ObservedAt = time.Time{}, time.Time{}
	for i := range paths.Worktrees {
		paths.Worktrees[i].Path = nil
	}
	if !reflect.DeepEqual(report, paths) {
		t.Fatal("status and --repo selected different reports for the same directory")
	}
	if after := snapshotStatusGitFiles(t, f.repo); !reflect.DeepEqual(before, after) {
		t.Fatal("status changed Git metadata, refs or index")
	}
}

func TestStatusThirtyThreeWorktrees(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "main")
	for i := 1; i < 33; i++ {
		branch := fmt.Sprintf("worker-%02d", i)
		f.gitRun(t, f.repo, "worktree", "add", "--quiet", "-b", branch, filepath.Join(f.root, branch))
	}
	f.gitRun(t, f.repo, "commit", "--quiet", "--allow-empty", "-m", "advance main")
	statusFixtureWrite(t, filepath.Join(f.repo, "fixture-tracked"), "current edit\n")
	statusFixtureWrite(t, filepath.Join(f.root, "worker-01", "fixture-tracked"), "sibling edit\n")
	before := snapshotStatusGitFiles(t, f.repo)
	report := decodeStatusProcess(t, invokeStatusProcess(t, f, f.repo, "--json"))
	if report.Total != 33 || report.Coverage != "complete" {
		gaps := make(map[string]int)
		for _, w := range report.Worktrees {
			for _, gap := range w.Gaps {
				gaps[gap]++
			}
		}
		t.Fatalf("large fixture returned %d rows with %s coverage and gaps %v", report.Total, report.Coverage, gaps)
	}
	for i, row := range report.Worktrees {
		branch, state, behind := fmt.Sprintf("worker-%02d", i), "clean", 1
		if i == 0 {
			branch, behind = "main", 0
		}
		if i < 2 {
			state = "changed"
		}
		if row.Branch == nil || *row.Branch != branch || row.State != state || row.Ahead == nil || *row.Ahead != 0 || row.Behind == nil || *row.Behind != behind || len(row.Gaps) != 0 || row.Path != nil {
			t.Fatalf("row %d did not match fixture %s: %+v", i, branch, row)
		}
	}
	if after := snapshotStatusGitFiles(t, f.repo); !reflect.DeepEqual(before, after) {
		t.Fatal("status changed Git metadata, refs or index in the large fixture")
	}
}

func TestStatusMissingBaseTextInPipe(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "topic")
	out := invokeStatusProcess(t, f, f.repo)
	parts := []string{
		"1 worktree · local base unavailable · partial",
		"Here  w1  topic  clean",
		"missing_base (1)",
		"No file changes observed. Commit comparison unavailable. Supply a local --base ref.",
	}
	for _, part := range parts {
		if !bytes.Contains(out, []byte(part)) {
			t.Fatalf("redirected text missing %q: %s", part, out)
		}
	}
}

func TestStatusSignalCancelsGit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	pidPath := filepath.Join(root, "git.pid")
	git := filepath.Join(root, "git")
	// The test double replaces itself with a sleeper so the PID identifies
	// the blocked child AgentView has to interrupt and reap.
	script := "#!/bin/sh\nprintf '%s\\n' \"$$\" > git.pid\nexec /bin/sleep 30\n"
	if err := os.WriteFile(git, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, "status", "--json")
	cmd.Dir, cmd.Env = root, statusGitEnv(root, root)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	var pid int
	for pid <= 0 && ctx.Err() == nil {
		data, err := os.ReadFile(pidPath)
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if pid == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if pid <= 0 {
		t.Fatal("fake Git did not start")
	}
	childReaped := false
	t.Cleanup(func() {
		if !childReaped {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	waited = true
	if err != nil || stdout.Len() != 0 {
		t.Fatalf("signal exit: %v, stdout %q, stderr %q", err, &stdout, &stderr)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("Git child survived status cancellation: %v", err)
	}
	childReaped = true
}
