//go:build darwin || linux

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func repo(t *testing.T, commit bool) string {
	t.Helper()
	home := t.TempDir()
	// Keep system Git LFS filters out of the fixture without relaxing the
	// production environment policy. Local config remains active.
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		t.Fatal("need an absolute Git executable")
	}
	wrapper := "#!/bin/sh\nexport GIT_CONFIG_NOSYSTEM=1\nexec '" + strings.ReplaceAll(path, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(home, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	dir := filepath.Join(home, "primary")
	setupGit(t, home, "init", "-q", "-b", "main", dir)
	if commit {
		setupGit(t, dir, "commit", "-qm", "initial", "--allow-empty")
	}
	return dir
}

func setupGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%q: %v %s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func observe(t *testing.T, dir string) Report {
	t.Helper()
	r, err := Scan(t.Context(), Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestInventory(t *testing.T) {
	dir := repo(t, true)
	home := filepath.Dir(dir)
	linked := filepath.Join(home, "with space\nline")
	setupGit(t, dir, "worktree", "add", "-qb", "(detached)", linked)
	setupGit(t, linked, "commit", "-qm", "ahead", "--allow-empty")
	detached := filepath.Join(home, "locked")
	setupGit(t, dir, "worktree", "add", "--detach", detached)
	setupGit(t, dir, "worktree", "lock", detached)
	setupGit(t, dir, "commit", "-qm", "main", "--allow-empty")
	for _, name := range []string{"staged", "new\nfile"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("a"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setupGit(t, dir, "add", "staged")
	if err := os.WriteFile(filepath.Join(dir, "staged"), []byte("more"), 0600); err != nil {
		t.Fatal(err)
	}
	before := setupGit(t, dir, "show-ref")
	index := filepath.Join(dir, ".git", "index")
	b, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(linked, "a")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	r := observe(t, sub)
	if r.Total != 3 || r.Coverage != "complete" {
		t.Fatalf("%+v", r)
	}
	current, changed, locked := r.Worktrees[0], r.Worktrees[1], r.Worktrees[2]
	if !current.Current || current.Head != "branch" || *current.Branch != "(detached)" || *current.Ahead != 1 || *current.Behind != 1 || current.Action != "compare_commits" {
		t.Fatalf("%+v", current)
	}
	if *changed.Changes != (Changes{Staged: 1, Unstaged: 1, UntrackedEntries: 1}) || changed.Path != nil || r.Next().Key != "w2" {
		t.Fatalf("%+v", changed)
	}
	if !locked.Locked || locked.Head != "detached" || locked.Branch != nil || *locked.Ahead != 0 || *locked.Behind != 1 || locked.Action != "none" {
		t.Fatalf("%+v", locked)
	}
	after, err := os.ReadFile(index)
	if err != nil || !slices.Equal(b, after) || setupGit(t, dir, "show-ref") != before {
		t.Fatal("scan modified refs or index")
	}
}

func TestUnbornAndBase(t *testing.T) {
	dir := repo(t, false)
	r := observe(t, dir)
	w := r.Worktrees[0]
	if r.Base.Ref != nil || w.Head != "unborn" || w.OID != nil || w.State != "clean" || !slices.Equal(w.Gaps, []string{"missing_base", "unborn"}) {
		t.Fatalf("%+v", w)
	}
	setupGit(t, dir, "commit", "--allow-empty", "-qm", "init")
	for _, bad := range []string{"--all", "main", "refs/heads/main~1", "refs/heads/missing", "refs/tags/test", "refs/remotes/main"} {
		if _, err := Scan(t.Context(), Options{Dir: dir, Base: bad}); !errors.Is(err, ErrInvalidBase) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	for _, ref := range []string{"refs/heads/main", "refs/remotes/origin/main", "refs/remotes/origin/trunk"} {
		if ref != "refs/heads/main" {
			setupGit(t, dir, "update-ref", ref, "HEAD")
		}
		if ref == "refs/remotes/origin/trunk" {
			setupGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", ref)
		}
		r = observe(t, dir)
		if r.Base.Ref == nil || *r.Base.Ref != ref {
			t.Fatal(ref, r)
		}
	}
	setupGit(t, dir, "switch", "--orphan", "disconnected")
	setupGit(t, dir, "commit", "--allow-empty", "-qm", "new root")
	w = observe(t, dir).Worktrees[0]
	if w.Ahead != nil || w.Behind != nil || !slices.Equal(w.Gaps, []string{"unrelated"}) {
		t.Fatalf("%+v", w)
	}
}

func TestPrimarySubmodule(t *testing.T) {
	dir := repo(t, true)
	setupGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", dir, "nested")
	path := filepath.Join(dir, "nested")
	r, err := Scan(t.Context(), Options{Dir: path, IncludePaths: true})
	if err != nil || r.Total != 1 || !r.Worktrees[0].Current || r.Worktrees[0].State != "clean" || !os.SameFile(directory(*r.Worktrees[0].Path), directory(path)) {
		t.Fatalf("%+v %v", r, err)
	}
}
func TestInaccessibleSiblings(t *testing.T) {
	dir := repo(t, true)
	path := filepath.Join(dir, "linked")
	setupGit(t, dir, "worktree", "add", "-qb", "linked", path)
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		r := observe(t, dir)
		if r.Total != 2 || r.Coverage != "partial" {
			t.Fatalf("%+v", r)
		}
		w := r.Worktrees[1]
		if w.State != "unknown" || w.Head != "unknown" || w.OID != nil || w.Changes != nil || w.Ahead != nil || len(w.Gaps) == 0 {
			t.Fatalf("%+v", w)
		}
	}
	check()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	check()
	setupGit(t, path, "init", "-qb", "linked")
	check()
}

type instrumented func(context.Context, string, ...string) ([]byte, error)

func (f instrumented) run(ctx context.Context, d string, a ...string) ([]byte, error) {
	return f(ctx, d, a...)
}

// Use deterministic responses for fault injection so a Git startup delay
// cannot mask the failure being exercised.
func singleCheckout(t *testing.T) (string, gitClient) {
	t.Helper()
	dir := t.TempDir()
	oid := strings.Repeat("a", 40)
	replies := map[string]string{
		"rev-parse --show-toplevel":                         dir + "\n",
		"rev-parse --path-format=absolute --git-common-dir": dir + "\n",
		"rev-parse --absolute-git-dir":                      dir + "\n",
		"worktree list --porcelain -z":                      "worktree " + dir + "\x00HEAD " + oid + "\x00branch refs/heads/main\x00\x00",
		"rev-parse --is-inside-work-tree --show-prefix --path-format=absolute --git-common-dir": "true\n\n" + dir + "\n",
		"symbolic-ref -q refs/remotes/origin/HEAD":                                              "refs/heads/main\n",
		"check-ref-format refs/heads/main":                                                      "",
		"show-ref --verify --quiet refs/heads/main":                                             "",
		"show-ref --verify --hash refs/heads/main":                                              oid + "\n",
		"cat-file -t " + oid:                                                                    "commit\n",
		"rev-parse --is-shallow-repository":                                                     "false\n",
		"symbolic-ref -q HEAD":                                                                  "refs/heads/main\n",
		"rev-parse --verify --quiet HEAD":                                                       oid + "\n",
	}
	return dir, instrumented(func(ctx context.Context, d string, a ...string) ([]byte, error) {
		switch a[0] {
		case "status":
			return []byte("# branch.oid " + oid + "\x00# branch.head main\x00"), nil
		case "config":
			return nil, errGitMiss
		}
		if a[0] == "rev-parse" && a[len(a)-1] == "--" {
			return []byte("true\n\n" + dir + "\n" + oid + "\nrefs/heads/main\n--\n"), nil
		}
		b, ok := replies[strings.Join(a, " ")]
		if !ok {
			t.Errorf("unexpected command %q", a)
			return nil, errGitFailed
		}
		return []byte(b), nil
	})
}

func TestProbeFailures(t *testing.T) {
	dir, git := singleCheckout(t)
	for _, tc := range []struct {
		cmd, gap string
		err      error
	}{
		{"status", "status_unreadable", errGitWarning}, {"status", "timeout", context.DeadlineExceeded},
		{"status", "output_limit", errOutputLimit}, {"config", "filter_config", nil},
		{"rev-parse", "identity_changed", errGitMiss}, {"rev-parse", "shallow", nil},
	} {
		t.Run(tc.gap, func(t *testing.T) {
			client := instrumented(func(ctx context.Context, d string, a ...string) ([]byte, error) {
				if a[0] == "status" && tc.cmd == "config" {
					t.Error("status after configured filter")
				}
				if a[0] == tc.cmd {
					switch a[0] {
					case "rev-parse":
						if tc.gap == "identity_changed" && a[len(a)-1] == "--" {
							return []byte("true\n\n" + dir + "\n" + strings.Repeat("b", 40) + "\nrefs/heads/main\n--\n"), nil
						}
						if tc.gap == "shallow" && a[1] == "--is-shallow-repository" {
							return []byte("true\n"), nil
						}
					case "symbolic-ref":
						if a[2] == "HEAD" {
							return nil, tc.err
						}
					default:
						return nil, tc.err
					}
				}
				return git.run(ctx, d, a...)
			})
			r, err := scan(t.Context(), Options{Dir: dir}, client, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			w := r.Worktrees[0]
			if !slices.Equal(w.Gaps, []string{tc.gap}) || r.Coverage != "partial" {
				t.Fatalf("%+v", w)
			}
			if tc.gap == "shallow" {
				if w.Ahead != nil || w.Behind != nil || w.State != "clean" {
					t.Fatal(w)
				}
			} else if w.Changes != nil || w.State != "unknown" || w.Action != "inspect_checkout" {
				t.Fatal(w)
			}
		})
	}
}

func TestRejectBadInventory(t *testing.T) {
	dir, git := singleCheckout(t)
	for _, reason := range []string{"duplicate", "over limit", "root changed"} {
		t.Run(reason, func(t *testing.T) {
			validations := 0
			client := instrumented(func(ctx context.Context, d string, a ...string) ([]byte, error) {
				b, err := git.run(ctx, d, a...)
				if a[0] == "worktree" {
					switch reason {
					case "duplicate":
						return append(b, b...), nil
					case "over limit":
						for i := range 256 {
							b = append(b, []byte("worktree "+dir+strings.Repeat("x", i+1)+"\x00HEAD "+strings.Repeat("a", 40)+"\x00detached\x00\x00")...)
						}
					}
				}
				if a[0] == "rev-parse" && a[1] == "--is-inside-work-tree" {
					validations++
					if validations == 3 {
						return nil, errGitFailed
					}
				}
				return b, err
			})
			if r, err := scan(t.Context(), Options{Dir: dir}, client, time.Now); err == nil || r.Total != 0 {
				t.Fatal("accepted bad registry", r.Total)
			}
		})
	}
}

func TestStableReport(t *testing.T) {
	at := time.Unix(1234, 0)
	rows := []result{
		{row: Worktree{Changes: &Changes{Conflicts: 1}}, root: "b"},
		{row: Worktree{Changes: &Changes{Conflicts: 1}}, root: "a"},
		{row: Worktree{Gaps: []string{"timeout", "timeout"}}},
		{row: Worktree{Changes: &Changes{}, Current: true}},
	}
	for i := range rows {
		rows[i].row.classify()
	}
	first := assemble(at, Base{}, slices.Clone(rows))
	slices.Reverse(rows)
	second := assemble(at, Base{}, rows)
	if !reflect.DeepEqual(first, second) || rows[1].root != "a" || !first.Worktrees[0].Current || first.Next().Key != "w2" || first.Next().Action != "resolve_conflicts" || len(first.Worktrees[3].Gaps) != 1 {
		t.Fatal(first)
	}
}
