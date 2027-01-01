//go:build darwin || linux

package localcheck

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fixture(t *testing.T, scope Scope, script string) *Plan {
	t.Helper()
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(bin, "browsers"))
	name := strings.Fields(string(scope))[0]
	path := filepath.Join(bin, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := Prepare(root, scope)
	if err != nil || plan.Scope() != scope || filepath.Base(plan.Executable()) != name {
		t.Fatalf("prepare %s: %v", scope, err)
	}
	return plan
}

func TestFixedPlan(t *testing.T) {
	for _, scope := range []Scope{"", "make", "make ci extra", "npm run test", "npm run test:e2e; echo private"} {
		if p, err := Prepare(t.TempDir(), scope); err != errUnavailable || p != nil {
			t.Fatalf("accepted non-fixed command %q", scope)
		}
	}
	t.Setenv("NODE_OPTIONS", "private")
	t.Setenv("MAKEFLAGS", "private")
	t.Setenv("GITHUB_TOKEN", "private")
	t.Setenv("GOFLAGS", "private")
	plan := fixture(t, CI, `
test "$#" = 1 && test "$1" = ci || exit 8
test -z "${NODE_OPTIONS-}${MAKEFLAGS-}${GITHUB_TOKEN-}${GOFLAGS-}"
test -z "${PLAYWRIGHT_BROWSERS_PATH-}"
test "$NO_COLOR" = 1
if read -r line; then exit 9; fi
touch ran
echo private-output
echo '`+ciMarker+`'`)
	marker := filepath.Join(plan.Root(), "ran")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("preparing the check launched it")
	}
	got := plan.Run(t.Context())
	if got.State != Exited || got.ExitCode == nil || *got.ExitCode != 0 || got.Summary != (Summary{CICompleted: true}) {
		t.Fatalf("unexpected CI result: %+v", got)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("wrong working directory")
	}
}

func TestCheckBrowserCache(t *testing.T) {
	plan := fixture(t, Browser, `test -d "$PLAYWRIGHT_BROWSERS_PATH"`)
	if err := os.Mkdir(os.Getenv("PLAYWRIGHT_BROWSERS_PATH"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := plan.Run(t.Context()); got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatal("browser check lost the configured installation")
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "0")
	if plan.Unchanged() {
		t.Fatal("cache change must invalidate the preview")
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "./relative")
	if _, err := Prepare(plan.Root(), Browser); err != errUnavailable {
		t.Fatal("relative browser cache accepted")
	}
}

func TestCheckRejectsDrift(t *testing.T) {
	for _, change := range []string{"root", "executable", "environment", "relative PATH"} {
		t.Run(change, func(t *testing.T) {
			plan := fixture(t, Browser, "exit 0")
			switch change {
			case "environment":
				t.Setenv("HOME", t.TempDir())
			case "relative PATH":
				t.Setenv("PATH", os.Getenv("PATH")+":.")
			case "root", "executable":
				path := plan.Root()
				if change == "executable" {
					path = plan.Executable()
				}
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if change == "root" {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if plan.Unchanged() || plan.Run(t.Context()) != (Result{State: NotStarted}) {
				t.Fatal("ran a changed plan")
			}
		})
	}
}

func TestCheckExitSeparateFromSummary(t *testing.T) {
	for _, tc := range []struct {
		script string
		code   int
		passed int
	}{
		{"exit 0", 0, 0},
		{"echo '2 passed (1s)'", 0, 0},
		{"echo 'Running 2 tests using 1 worker'; echo '2 passed (1s)'", 0, 2},
		{"echo 'Running 2 tests using 1 worker'; echo '2 passed (1s)'; exit 7", 7, 2},
		{"echo 'Running 2 tests using 1 worker'; echo '2 passed (1s)'; echo '1 failed' >&2", 0, 0},
	} {
		plan := fixture(t, Browser, `test "$#" = 2 && test "$1" = run && test "$2" = test:e2e || exit 8
`+tc.script)
		got := plan.Run(t.Context())
		if got.State != Exited || got.ExitCode == nil || *got.ExitCode != tc.code || got.Summary != (Summary{Passed: tc.passed}) {
			t.Errorf("%s: %+v", tc.script, got)
		}
	}
}

func TestCheckOutputLimit(t *testing.T) {
	plan := fixture(t, CI, `
dd if=/dev/zero bs=1024 count=600 2>/dev/null
dd if=/dev/zero bs=1024 count=600 1>&2 2>/dev/null
sleep 30`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if got := plan.Run(ctx); got != (Result{State: OutputLimit}) {
		t.Fatalf("expected shared cap: %+v", got)
	}
}

func TestCheckInterrupt(t *testing.T) {
	plan := fixture(t, Browser, `
sleep 30 &
echo $! > child
wait`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan Result, 1)
	go func() { result <- plan.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	var pid int
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(plan.Root(), "child"))
		if err == nil && len(data) > 0 {
			pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil && pid > 1 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 1 {
		t.Fatal("child did not start")
	}
	cancel()
	select {
	case got := <-result:
		if got != (Result{State: Interrupted}) {
			t.Fatalf("interrupt produced evidence: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interruption did not stop the check")
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("check descendant still present")
}

func TestCheckTimeout(t *testing.T) {
	plan := fixture(t, CI, "sleep 30")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if got := plan.Run(ctx); got != (Result{State: TimedOut}) {
		t.Fatalf("timeout produced evidence: %+v", got)
	}
}

func TestCheckIncomplete(t *testing.T) {
	for _, script := range []string{"kill -TERM $$", "sleep 30 &"} {
		plan := fixture(t, CI, "echo '"+ciMarker+"'\n"+script)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		got := plan.Run(ctx)
		cancel()
		if got != (Result{State: Incomplete}) {
			t.Fatalf("unexpected evidence after signal or open pipe: %+v", got)
		}
	}
}

func TestCheckCanceledBeforeStart(t *testing.T) {
	plan := fixture(t, CI, "touch ran")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := plan.Run(ctx); got != (Result{State: Interrupted}) {
		t.Fatalf("cancellation before start: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(plan.Root(), "ran")); !os.IsNotExist(err) {
		t.Fatal("canceled command executed")
	}
}
