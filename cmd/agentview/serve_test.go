package main

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
)

func TestRovoServeOptInRoots(t *testing.T) {
	t.Setenv("CODEX_HOME", "/test/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "/test/claude")
	defaults := serveRoots("/test/home", "all", "", false)
	if len(defaults) != 2 || defaults[0].Agent != "codex" || defaults[1].Agent != "claude" {
		t.Fatalf("default discovery changed: %+v", defaults)
	}
	roots := serveRoots("/test/home", "all", "", true)
	if len(roots) != 3 || roots[2].Path != filepath.Join("/test/home", ".rovodev", "sessions") {
		t.Fatalf("opt-in: %+v", roots)
	}
	for _, custom := range []string{"", "/test/custom"} {
		roots := serveRoots("/test/home", "rovo", custom, false)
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
