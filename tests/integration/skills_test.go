//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOptionalSkillInstallation(t *testing.T) {
	home := t.TempDir()
	claude := filepath.Join(home, "claude-config")
	run := func(agent, action string, exit int) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), operationDeadline)
		defer cancel()
		cmd := exec.CommandContext(ctx, agentviewBinary, "skills", action, "--agent", agent)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "CLAUDE_CONFIG_DIR=" + claude, "GORACE=atexit_sleep_ms=0"}
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit || (exit != 0 && (errOut.Len() == 0 || out.Len() != 0)) {
			t.Fatalf("%s %s: %v %q %q", action, agent, err, out.String(), errOut.String())
		}
		return out.String()
	}
	for _, c := range []struct{ agent, base, invocation string }{{"claude", claude, "/agentview-verify"}, {"codex", filepath.Join(home, ".agents"), "$agentview-verify"}} {
		if text := run(c.agent, "install", 0); !strings.Contains(text, c.invocation) {
			t.Errorf("how to invoke: %s", text)
		}
		dest := filepath.Join(c.base, "skills", "agentview-verify")
		read := func(path string) []byte {
			t.Helper()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		// The public package contract is a verbatim copy of the portable skill,
		// with the Codex companion file only for the Codex host.
		files := []string{"SKILL.md"}
		if c.agent == "codex" {
			files = append(files, "agents/openai.yaml")
		} else if _, err := os.Stat(filepath.Join(dest, "agents")); !os.IsNotExist(err) {
			t.Fatal("unexpected companion in Claude installation")
		}
		for _, file := range files {
			if !bytes.Equal(read(filepath.Join(dest, file)), read(filepath.Join("..", "..", "skills", "agentview-verify", file))) {
				t.Fatalf("incomplete installation of %s", file)
			}
		}
		run(c.agent, "install", 0)
		file := filepath.Join(dest, "SKILL.md")
		original := read(file)
		if err := os.WriteFile(file, []byte("custom"), 0600); err != nil {
			t.Fatal(err)
		}
		run(c.agent, "install", 1)
		run(c.agent, "uninstall", 1)
		if string(read(file)) != "custom" {
			t.Fatal("lost user edits")
		}
		if err := os.WriteFile(file, original, 0600); err != nil {
			t.Fatal(err)
		}
		run(c.agent, "uninstall", 0)
		run(c.agent, "uninstall", 0)
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatalf("skill remains: %v", err)
		}
	}
}
