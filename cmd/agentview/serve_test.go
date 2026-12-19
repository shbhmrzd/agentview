package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRovoServeOptInRoots(t *testing.T) {
	t.Setenv("CODEX_HOME", "/test/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "/test/claude")
	defaults := serveRoots("/test/home", "all", "", false, false)
	if len(defaults) != 2 || defaults[0].Agent != "codex" || defaults[1].Agent != "claude" {
		t.Fatalf("default discovery changed: %+v", defaults)
	}
	roots := serveRoots("/test/home", "all", "", true, false)
	if len(roots) != 3 || roots[2].Path != filepath.Join("/test/home", ".rovodev", "sessions") {
		t.Fatalf("opt-in: %+v", roots)
	}
	for _, custom := range []string{"", "/test/custom"} {
		roots := serveRoots("/test/home", "rovo", custom, false, false)
		want := filepath.Join("/test/home", ".rovodev", "sessions")
		if custom != "" {
			want = custom
		}
		if len(roots) != 1 || roots[0].Agent != "rovo" || roots[0].Path != want {
			t.Fatalf("single Rovo root: %+v", roots)
		}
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

func TestCopilotServeRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/test/copilot")
	defaults := serveRoots("/test", "all", "", false, false)
	if len(defaults) != 2 || defaults[0].Agent != "codex" || defaults[1].Agent != "claude" {
		t.Fatal("default discovery changed")
	}
	all := serveRoots("/test", "all", "", true, true)
	if len(all) != 4 || all[3].Agent != "copilot" || all[3].Path != "/test/copilot/session-state" {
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
