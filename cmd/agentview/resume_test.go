//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/handoff"
)

func TestResumeHelpAndPrivateUsageErrors(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, args := range [][]string{{"--help"}, {"resume", "--help"}} {
		var out, errOut bytes.Buffer
		if code := run(t.Context(), args, &out, &errOut); code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), resumeUsage) {
			t.Fatalf("help code %d, output %q, stderr %q", code, &out, &errOut)
		}
	}
	for _, args := range [][]string{{"private-id"}, {"--session"}, {"--agent", "codex"}, {"--session", "private-id"}, {"--include-content"}, {"--json=private-id"}, {"--repo=", "--json"}, {"--paths"}, {"--agent=private-id", "--agent=private-id"}} {
		var out, errOut bytes.Buffer
		if code := runResume(t.Context(), args, &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "usage") || strings.Contains(errOut.String(), "private-id") {
			t.Fatalf("usage code %d, output %q, stderr %q", code, &out, &errOut)
		}
	}
}

func resumeTestRepo(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(git) {
		t.Fatal("need an absolute Git executable")
	}
	home := t.TempDir()
	wrapper := "#!/bin/sh\nexport GIT_CONFIG_NOSYSTEM=1\nexec '" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(home, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	repo := filepath.Join(home, "private-checkout")
	resumeTestGit(t, home, "init", "-q", "-b", "main", repo)
	resumeTestGit(t, repo, "commit", "--allow-empty", "-qm", "private-commit-message")
	resumeTestGit(t, repo, "switch", "-qc", "private-branch")
	return repo
}

func resumeTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture Git %q: %v %s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func resumeTestBrief(t *testing.T, repo string, selectSource resumeSource, args ...string) handoff.Brief {
	t.Helper()
	var out, errOut bytes.Buffer
	args = append([]string{"--repo", repo, "--json"}, args...)
	if code := runResumeWithSource(t.Context(), args, &out, &errOut, selectSource); code != 0 || errOut.Len() != 0 {
		t.Fatalf("resume code %d, output %q, stderr %q", code, &out, &errOut)
	}
	for _, private := range []string{"private-checkout", "private-commit-message", "private-branch", "private-session", "private-provider", "private-contents"} {
		if strings.Contains(out.String(), private) {
			t.Fatalf("brief contains %q: %s", private, &out)
		}
	}
	var brief handoff.Brief
	if err := json.Unmarshal(out.Bytes(), &brief); err != nil {
		t.Fatal(err)
	}
	if brief.Kind != "handoff" || brief.SchemaVersion != 1 || brief.ObservedAt.IsZero() || brief.Workspace.Alias != "w1" {
		t.Fatalf("unexpected brief: %+v", brief)
	}
	return brief
}

func TestResumeGitOnlyAndUnsupportedSelectionSkipProvider(t *testing.T) {
	repo := resumeTestRepo(t)
	sibling := filepath.Join(filepath.Dir(repo), "sibling")
	resumeTestGit(t, repo, "worktree", "add", "-qb", "other", sibling)
	if err := os.WriteFile(filepath.Join(sibling, "private-contents"), []byte("private-contents"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, state, gap string
		args             []string
	}{
		{"default", "not_requested", "", nil},
		{"unsupported", "unavailable", "unsupported_provider", []string{"--agent", "private-provider", "--session", "private-session", "--include-content"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			brief := resumeTestBrief(t, repo, func(context.Context, string, string, string, string, string, bool) handoff.Evidence {
				t.Fatal("provider accessed without an explicit supported selection")
				return handoff.Evidence{}
			}, tc.args...)
			if brief.Selection.State != tc.state || brief.Selection.Gap != tc.gap || len(brief.Sources) != 0 {
				t.Fatalf("unexpected selection: %+v, sources %+v", brief.Selection, brief.Sources)
			}
			if brief.Workspace.OthersChanged != 1 || brief.Workspace.Git.State != "clean" {
				t.Fatalf("sibling changes merged into current: %+v", brief.Workspace)
			}
		})
	}
	var output bytes.Buffer
	if code := run(t.Context(), []string{"resume", "--repo", repo}, &output, io.Discard); code != 0 || !strings.Contains(output.String(), "Refresh") || strings.Contains(output.String(), "private-") {
		t.Fatalf("text code %d, output %q", code, output.String())
	}
}

func TestResumeDropsSourceWhenCheckoutDriftsDuringRead(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testing.T, string)
	}{
		{"stable", nil},
		{"branch at same commit", func(t *testing.T, dir string) {
			resumeTestGit(t, dir, "switch", "-qc", "new-branch")
		}},
		{"new head on same branch", func(t *testing.T, dir string) {
			resumeTestGit(t, dir, "commit", "--allow-empty", "-qm", "new commit")
		}},
		{"checkout directory replacement", func(t *testing.T, dir string) {
			resumeRename(t, dir, dir+".old")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			resumeRename(t, filepath.Join(dir+".old", ".git"), filepath.Join(dir, ".git"))
		}},
		{"common directory replacement", func(t *testing.T, dir string) {
			gitDir := filepath.Join(dir, ".git")
			resumeRename(t, gitDir, gitDir+".old")
			if err := os.CopyFS(gitDir, os.DirFS(gitDir+".old")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := resumeTestRepo(t)
			physical, err := filepath.EvalSymlinks(repo)
			if err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(filepath.Dir(repo), "link")
			if err := os.Symlink(repo, link); err != nil {
				t.Fatal(err)
			}
			head := resumeTestGit(t, repo, "rev-parse", "HEAD")
			providerRoot := filepath.Join(filepath.Dir(repo), "provider-config")
			t.Setenv("CODEX_HOME", providerRoot)
			called := false
			brief := resumeTestBrief(t, link, func(_ context.Context, provider, id, root, checkout, oid string, content bool) handoff.Evidence {
				called = true
				if provider != "codex" || id != "private-session" || root != filepath.Join(providerRoot, "sessions") || checkout != physical || oid != head || !content {
					t.Fatalf("unexpected selection: %q, %q, %q, %q, %q, %v", provider, id, root, checkout, oid, content)
				}
				if test.change != nil {
					test.change(t, repo)
				}
				return handoff.Evidence{Selection: "selected", Provider: "codex", Revision: "matches", Checks: []handoff.Check{{Scope: "go_test", Outcome: "pass", Count: 1}}}
			}, "--agent", "codex", "--session=private-session", "--include-content")
			if !called {
				t.Fatal("explicit selection did not reach the source reader")
			}
			if test.change == nil {
				if brief.Selection.State != "selected" || len(brief.Sources) != 1 || len(brief.Sources[0].Checks) != 1 {
					t.Fatalf("stable checkout lost evidence: %+v", brief)
				}
			} else if brief.Selection.State != "unavailable" || brief.Selection.Gap != "checkout_changed" || len(brief.Sources) != 0 || brief.Workspace.Git.State != "clean" {
				t.Fatalf("drifted checkout retained evidence or lost Git facts: %+v", brief)
			}
		})
	}
}

func resumeRename(t *testing.T, oldPath, newPath string) {
	t.Helper()
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
}
