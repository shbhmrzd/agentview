//go:build darwin || linux

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fakeGit(t *testing.T, body string) gitClient {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	git, err := newGit()
	if err != nil {
		t.Fatal(err)
	}
	return git
}

func TestGitArgumentsAndEnvironment(t *testing.T) {
	for _, key := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
		"GIT_TRACE", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
		"GIT_PAGER", "GIT_SSH_COMMAND", "GIT_EXEC_PATH", "OTHER_SECRET",
		"LC_ALL", "GIT_TERMINAL_PROMPT", "GIT_ALLOW_PROTOCOL", "GIT_NO_REPLACE_OBJECTS",
	} {
		t.Setenv(key, "inherited-marker")
	}
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	git := fakeGit(t, `printf '%s\0' "$@" > argv; /usr/bin/env > env; printf result`)
	dir := t.TempDir()
	out, err := git.run(context.Background(), dir, "show-ref", "--verify", "ref with\nspace")
	if string(out) != "result" || err != nil {
		t.Fatalf("run = %q, %v", out, err)
	}
	argv, err := os.ReadFile(filepath.Join(dir, "argv"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--no-pager", "--no-optional-locks", "--no-lazy-fetch",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"-c", "core.untrackedCache=false", "show-ref", "--verify", "ref with\nspace",
	}
	if string(argv) != strings.Join(want, "\x00")+"\x00" {
		t.Fatalf("argv = %q", argv)
	}
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(env), "inherited-marker") {
		t.Fatal("child inherited an excluded environment variable")
	}
	for _, pair := range []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_REPLACE_OBJECTS=1",
	} {
		if !strings.Contains("\n"+string(env), "\n"+pair+"\n") {
			t.Errorf("child environment missing %s", pair)
		}
	}
}

func TestGitRejectsRelativeExecutable(t *testing.T) {
	fakeGit(t, "exit 0")
	t.Chdir(os.Getenv("PATH"))
	t.Setenv("PATH", ".")
	t.Setenv("GODEBUG", "execerrdot=0")
	if git, err := newGit(); git != nil || !errors.Is(err, errGitUnavailable) {
		t.Fatalf("relative git resolved: %v, %v", git, err)
	}
}

func TestGitClassifiesFailures(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		want         error
	}{
		{"miss", "exit 1", errGitMiss},
		{"stdout is not a miss", "printf private; exit 1", errGitFailed},
		{"stderr is not a miss", "printf private >&2; exit 1", errGitFailed},
		{"zero exit warning", "printf private; printf private >&2", errGitWarning},
		{"unsupported option", "printf 'unknown option: private' >&2; exit 129", errGitUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git := fakeGit(t, tc.script)
			out, err := git.run(context.Background(), t.TempDir(), "private")
			if out != nil || !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("run = %q, %v, want %v", out, err, tc.want)
			}
		})
	}
}

func TestGitOutputLimits(t *testing.T) {
	for _, tc := range []struct {
		name, command, script string
		want                  int
	}{
		{"normal exact", "worktree", "/bin/dd if=/dev/zero bs=1048576 count=1 2>/dev/null", 1 << 20},
		{"normal overflow", "worktree", "/bin/dd if=/dev/zero bs=1048576 count=1 2>/dev/null; printf x; exec /bin/sleep 30", 0},
		{"status exact", "status", "/bin/dd if=/dev/zero bs=1048576 count=4 2>/dev/null", 4 << 20},
		{"status overflow", "status", "/bin/dd if=/dev/zero bs=1048576 count=4 2>/dev/null; printf x; exec /bin/sleep 30", 0},
		{"stderr overflow", "status", "/bin/dd if=/dev/zero bs=17408 count=1 3>&2 2>/dev/null >&3; exec /bin/sleep 30", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git := fakeGit(t, tc.script)
			start := time.Now()
			out, err := git.run(context.Background(), t.TempDir(), tc.command)
			if tc.want == 0 {
				if out != nil || !errors.Is(err, errOutputLimit) {
					t.Fatalf("run = %d bytes, %v after %v", len(out), err, time.Since(start))
				}
				return
			}
			if len(out) != tc.want || err != nil {
				t.Fatalf("run = %d bytes, %v, want %d bytes", len(out), err, tc.want)
			}
		})
	}
}

func TestGitDeadline(t *testing.T) {
	git := fakeGit(t, "exec /bin/sleep 30")
	start := time.Now()
	out, err := git.run(context.Background(), t.TempDir(), "worktree")
	if elapsed := time.Since(start); out != nil || !errors.Is(err, context.DeadlineExceeded) ||
		elapsed < 2500*time.Millisecond || elapsed > 4500*time.Millisecond {
		t.Fatalf("run = %q, %v after %v", out, err, elapsed)
	}
}

func TestGitCancelsProcessGroup(t *testing.T) {
	for _, leader := range []struct {
		name string
		end  string
	}{
		{"waiting leader", "wait"},
		{"exited leader", "exit 1"},
	} {
		t.Run(leader.name, func(t *testing.T) {
			git := fakeGit(t, `/bin/sleep 30 & printf '%s %s\n' "$$" "$!" > ready; `+leader.end)
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := git.run(ctx, dir, "status")
				result <- err
			}()
			pids := waitForGitFixture(t, filepath.Join(dir, "ready"), result)
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("run error = %v, want cancellation", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("run did not promptly finish after cancellation")
			}
			for _, pid := range pids {
				waitForGitProcessExit(t, pid)
			}
		})
	}
}

func waitForGitFixture(t *testing.T, path string, result <-chan error) [2]int {
	t.Helper()
	deadline := time.Now().Add(gitProcessTimeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			fields := strings.Fields(string(data))
			if len(fields) == 2 {
				leader, leaderErr := strconv.Atoi(fields[0])
				child, childErr := strconv.Atoi(fields[1])
				if leaderErr == nil && childErr == nil && leader > 0 && child > 0 {
					return [2]int{leader, child}
				}
			}
		}
		select {
		case err := <-result:
			t.Fatalf("Git fixture exited before it reported its processes: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("Git fixture did not start")
	return [2]int{}
}

func waitForGitProcessExit(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		// An orphaned Linux process can remain a zombie until its new parent
		// reaps it. It has stopped and cannot retain an output pipe.
		if runtime.GOOS == "linux" {
			stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
			if err == nil && strings.Contains(string(stat), ") Z ") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Git fixture process %d survived cancellation", pid)
}

func TestFilterConfig(t *testing.T) {
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is unavailable")
	}
	version, err := exec.Command(path, "--version").Output()
	if err != nil {
		t.Fatal("could not determine Git version")
	}
	t.Log(strings.TrimSpace(string(version)))
	for _, scope := range []string{"local", "included global"} {
		t.Run(scope, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			git, err := newGit()
			if err != nil {
				t.Fatal(err)
			}
			// Match fixture setup on runners whose system Git config includes LFS.
			// Production must still honor every effective filter.
			isolated := git.(gitProcess)
			isolated.env = append(isolated.env, "GIT_CONFIG_NOSYSTEM=1")
			git = isolated
			dir := t.TempDir()
			runFixture := func(args ...string) {
				t.Helper()
				cmd := exec.Command(path, args...)
				cmd.Dir = dir
				cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "GIT_CONFIG_NOSYSTEM=1"}
				if err := cmd.Run(); err != nil {
					t.Fatalf("Git fixture setup failed: %v", err)
				}
			}
			runFixture("init", "-q")
			for name, data := range map[string]string{
				".gitattributes": "file filter=demo\n",
				"file":           "before\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			runFixture("add", "file")
			if err := os.WriteFile(filepath.Join(dir, "file"), []byte("after modification\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := checkFilters(context.Background(), git, dir); err != nil {
				t.Fatalf("filter-free checkout: %v", err)
			}
			filter := "printf invoked > canary; cat"
			if scope == "local" {
				runFixture("config", "filter.demo.clean", filter)
			} else {
				runFixture("config", "--global", "include.path", "included-git-config")
				runFixture("config", "--file", filepath.Join(home, "included-git-config"), "filter.demo.clean", filter)
			}
			if err := checkFilters(context.Background(), git, dir); !errors.Is(err, errFilterConfig) {
				t.Fatalf("filter-configured checkout = %v, want filter_config", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "canary")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("filter executed: %v", err)
			}
		})
	}
}
