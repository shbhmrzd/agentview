package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectoryArgumentsAndInspection(t *testing.T) {
	root := t.TempDir()
	for _, test := range []struct {
		args       []string
		code       int
		diagnostic string
	}{
		{[]string{"follow", "--agent", "codex"}, 2, "exactly one"},
		{[]string{"inspect", "--agent", "codex", "--dir", root, "--format", "bad"}, 2, "format must be"},
		{[]string{"follow", "--agent", "codex", "--file", "x", "--dir", root}, 2, "exactly one"},
		{[]string{"follow", "--agent", "unknown", "--dir", root}, 2, "claude, codex"},
		{[]string{"follow", "--agent", "codex", "--dir", root, "--history", "recent"}, 2, "none or all"},
		{[]string{"inspect", "--agent", "codex", "--dir", root, "--history", "none"}, 2, "requires history all"},
		{[]string{"follow", "--agent", "codex", "--file", "x", "--history", "none"}, 2, "only supported with --dir"},
		{[]string{"inspect", "--agent", "claude", "--dir", filepath.Join(root, "absent")}, 1, "cannot observe directory"},
	} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), test.args, &out, &errOut); code != test.code || !strings.Contains(errOut.String(), test.diagnostic) {
			t.Fatalf("%v: code=%d stderr=%s", test.args, code, errOut.String())
		}
	}
	const canary = "DIRECTORY_PRIVATE_PAYLOAD"
	path := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","sessionId":"session","message":{"content":"`+canary+`"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		args := []string{"inspect", "--agent", "claude", "--dir", root}
		if include {
			args = append(args, "--include-content")
		}
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != 0 {
			t.Fatalf("inspection: %d %s", code, errOut.String())
		}
		if strings.Contains(out.String(), canary) != include || !strings.Contains(out.String(), `"kind":"message.user"`) {
			t.Fatalf("capture/history default: %s", out.String())
		}
	}
}

func TestCopilotExplicitDirectoryAndCapture(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "session-state")
	folder := filepath.Join(state, "copilot-interleaved")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../testdata/copilot-interleaved.synthetic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "events.jsonl")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{home, folder} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), []string{"inspect", "--agent", "copilot", "--dir", root}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "session-state") || out.Len() != 0 {
			t.Fatalf("incorrect root: %d %s %s", code, out.String(), errOut.String())
		}
	}
	for _, capture := range []bool{false, true} {
		args := []string{"inspect", "--agent", "copilot", "--dir", state, "--format", "jsonl"}
		if capture {
			args = append(args, "--include-content")
		}
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != 0 {
			t.Fatalf("inspect: %d %s", code, errOut.String())
		}
		text := out.String()
		if strings.Contains(text, "SYNTHETIC_PROMPT") != capture || strings.Contains(text, "OMITTED_") ||
			strings.Count(text, `"status":"paired"`) != 2 || !strings.Contains(text, `"native_agent_id":"child-1"`) {
			t.Fatalf("capture or correlation changed: %s", text)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, after) {
		t.Fatal("source changed during inspection")
	}
}
