package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsRequireExplicitTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "config"))
	for _, args := range [][]string{{}, {"install"}, {"uninstall", "--agent", "all"}, {"install", "--agent", "codex", "extra"}, {"install", "--unknown"}, {"enable", "--agent", "claude"}} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), append([]string{"skills"}, args...), &out, &errOut)
		if code != 2 || errOut.Len() == 0 || out.Len() != 0 {
			t.Fatalf("%v: %d %q %q", args, code, out.String(), errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"skills", "--help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "uninstall") {
		t.Fatalf("missing help: %q", out.String())
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected write %v: %v", entries, err)
	}
}

func TestSkillsLifecycleFeedback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, step := range []struct{ action, prefix string }{
		{"install", "Installed "}, {"install", "Already installed "}, {"uninstall", "Removed "}, {"uninstall", "Already absent "},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), []string{"skills", step.action, "--agent", "codex"}, &out, &errOut)
		if code != 0 || errOut.Len() != 0 || !strings.HasPrefix(out.String(), step.prefix) || (step.action == "install") != strings.Contains(out.String(), "$agentview-verify") {
			t.Fatalf("%s: %d %q %q", step.action, code, out.String(), errOut.String())
		}
	}
}
