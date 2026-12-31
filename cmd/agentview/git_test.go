package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Keep host filters (e.g. Git LFS on CI) out of synthetic checkouts. The
// workspace scanner forwards PATH, HOME and XDG_CONFIG_HOME but not GIT_*,
// so the wrapper must set GIT_CONFIG_NOSYSTEM for the scanner's Git calls too.
func isolatedGitHome(t *testing.T) string {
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
	return home
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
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
