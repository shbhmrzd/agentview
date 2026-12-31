package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/dashboard"
)

func TestRovoServeRoots(t *testing.T) {
	const home = "/test/home"
	t.Setenv("CODEX_HOME", "/test/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "/test/claude")
	both := []dashboard.Root{
		{Agent: "rovo", Path: filepath.Join(home, ".rovo", "sessions"), WaitForCreation: true},
		{Agent: "rovo", Path: filepath.Join(home, ".rovodev", "sessions"), WaitForCreation: true},
	}
	for _, agent := range []string{"all", "rovo"} {
		roots := serveRoots(home, agent, "", true, false)
		if agent == "all" {
			if len(roots) != 4 || roots[0].Agent != "codex" || roots[1].Agent != "claude" {
				t.Fatalf("default providers: %+v", roots)
			}
			roots = roots[2:]
		}
		if !slices.Equal(roots, both) {
			t.Fatalf("wrong Rovo roots for %s: %+v", agent, roots)
		}
	}
	if custom := serveRoots(home, "rovo", "/custom", true, false); !slices.Equal(custom, []dashboard.Root{{Agent: "rovo", Path: "/custom"}}) {
		t.Fatalf("explicit directory must replace both defaults: %+v", custom)
	}
	if excluded := serveRoots(home, "all", "", false, false); len(excluded) != 2 || excluded[0].Agent != "codex" || excluded[1].Agent != "claude" {
		t.Fatalf("provider exclusion changed: %+v", excluded)
	}
	for _, args := range [][]string{{"--agent", "rovo", "--include-rovo"}, {"--include-rovo", "--dir", "/test/custom"}} {
		var output bytes.Buffer
		if code := runServe(context.Background(), args, &output, &output); code != 2 {
			t.Fatalf("invalid combination: %v = %d", args, code)
		}
	}
}

func TestServeTracesOnly(t *testing.T) {
	t.Setenv("HOME", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Allow startup to complete without holding the listener open.
	var out bytes.Buffer
	args := []string{"--traces-only", "--listen", "127.0.0.1:0"}
	if code := runServe(ctx, args, &out, &out); code != 0 {
		t.Fatalf("cannot serve traces without a home directory: %d %s", code, out.String())
	}
	printed := out.String()
	if !strings.HasPrefix(printed, "AgentView dashboard: http://127.0.0.1:") || !strings.Contains(printed, "/traces.html\n") || strings.Contains(printed, "token=") {
		t.Fatalf("unexpected trace viewer address: %s", printed)
	}
	for _, observer := range []string{"--agent=all", "--dir=/test/custom", "--include-rovo=false", "--include-copilot", "--include-content", "--poll=1s", "--max-record-bytes=4096"} {
		out.Reset()
		if code := runServe(ctx, append(args, observer), &out, &out); code != 2 || !strings.Contains(out.String(), "--traces-only") {
			t.Fatalf("expected %s to conflict with traces-only: %d %s", observer, code, out.String())
		}
	}
	out.Reset()
	if code := runServe(ctx, []string{"--traces-only", "--listen", "0.0.0.0:0"}, &out, &out); code != 1 || !strings.Contains(out.String(), "loopback") {
		t.Fatalf("expected loopback policy: %d %s", code, out.String())
	}
}

func TestServeDemoIsolation(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	for _, flag := range []string{"--agent=codex", "--dir=.", "--include-content=false", "--include-rovo=false", "--include-copilot", "--poll=1s", "--max-record-bytes=512", "--traces-only", "--companion"} {
		out.Reset()
		if code := runServe(ctx, []string{"--demo", flag}, &out, &out); code != 2 || strings.Contains(out.String(), "token=") {
			t.Fatalf("demo accepted %s: %d", flag, code)
		}
	}
	for _, tc := range []struct {
		flags []string
		code  int
		want  string
	}{
		{[]string{"--demo"}, 0, "Synthetic demo only"},
		{[]string{"--demo", "--listen", "127.0.0.1:0"}, 0, "/#token="},
		{[]string{"--demo", "--listen", "0.0.0.0:0"}, 1, "loopback"},
	} {
		out.Reset()
		if code := runServe(ctx, tc.flags, &out, &out); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v: exit %d, expected %d with %q", tc.flags, code, tc.code, tc.want)
		}
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
			t.Fatalf("demo left files after %v: %v %v", tc.flags, entries, err)
		}
	}
}

func TestCopilotServeRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/test/copilot")
	defaults := serveRoots("/test", "all", "", true, false)
	if len(defaults) != 4 || defaults[0].Agent != "codex" || defaults[1].Agent != "claude" {
		t.Fatal("default discovery changed")
	}
	all := serveRoots("/test", "all", "", true, true)
	if len(all) != 5 || all[4].Agent != "copilot" || all[4].Path != "/test/copilot/session-state" {
		t.Fatalf("missing opt-in: %+v", all)
	}
	t.Setenv("COPILOT_HOME", "")
	roots := serveRoots("/test", "copilot", "", false, false)
	if len(roots) != 1 || roots[0].Path != "/test/.copilot/session-state" {
		t.Fatalf("wrong default root: %+v", roots)
	}
	if custom := serveRoots("/test", "copilot", "/custom", false, false); len(custom) != 1 || custom[0].Path != "/custom" {
		t.Fatal("ignored explicit root")
	}
	for _, args := range [][]string{{"--agent", "copilot", "--include-copilot"}, {"--include-copilot", "--dir", "/custom"}, {"--agent", "copilot", "--include-rovo"}} {
		var out bytes.Buffer
		if code := runServe(context.Background(), args, &out, &out); code != 2 {
			t.Fatalf("invalid combination accepted: %v", args)
		}
	}
}
