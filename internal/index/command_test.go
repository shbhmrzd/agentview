package index

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestCommandRequiresCompleteNativeArguments(t *testing.T) {
	for _, tc := range []struct {
		provider, tool, input string
		clipped               bool
		want                  string
	}{
		{"claude", "Bash", `{"description":"ok","command":" a  b "}`, false, " a  b "},
		{"codex", "functions.exec_command", `{"cmd":"a\nb"}`, false, "a\nb"},
		{"codex", "exec_command", `{"cmd":"a"}`, true, ""},
		{"codex", "exec_command", `{"cmd":"a","cmd":"b"}`, false, ""},
		{"codex", "exec_command", `{"cmd":"a"}{}`, false, ""},
		{"codex", "exec_command", `{"cmd":"a"`, false, ""},
		{"codex", "exec_command", `{"cmd":["a"]}`, false, ""},
		{"claude", "Bash", `{"cmd":"a"}`, false, ""},
		{"claude", "Read", `{"command":"a"}`, false, ""},
		{"claude", "Bash", `{"COMMAND":"a"}`, false, ""},
		{"claude", "Bash", `{"command":" "}`, false, ""},
	} {
		req := &observe.Event{ToolName: tc.tool, ContentCaptured: true, Content: tc.input, ContentClipped: tc.clipped}
		if got, ok := shellCommand(tc.provider, req); got != tc.want || ok != (tc.want != "") {
			t.Fatalf("%+v: %q, %v", tc, got, ok)
		}
	}
}

func TestSearchCommandRejectsUnverifiedMatches(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store := filepath.Join(dir, "private")
	s := openTestStore(t, store)
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(dir, "session.jsonl")}
	data, err := os.ReadFile("../../testdata/claude.synthetic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	const cmd = "go test ./..."
	other := bytes.ReplaceAll(data, []byte("call-1"), []byte("call-2"))
	other = bytes.ReplaceAll(other, []byte(cmd), []byte(cmd+" -short"))
	data = bytes.Join([][]byte{data, other, other}, nil) // reused call-2 is ambiguous
	writeTranscript(t, src, data)
	if _, err := s.IndexFile(ctx, src); err != nil {
		t.Fatal(err)
	}
	q := Query{FailuresOnly: true, Limit: 10}
	check := func(want int, coverage CommandCoverage) {
		t.Helper()
		got, counts, err := s.SearchCommand(ctx, q, cmd)
		if err != nil || len(got) != want || counts != coverage {
			t.Fatalf("matches=%+v counts=%+v err=%v", got, counts, err)
		}
	}
	check(1, CommandCoverage{Candidates: 3, Compared: 2, Unsupported: 1})
	q.Limit = 2
	check(0, CommandCoverage{Candidates: 2, Compared: 1, Unsupported: 1})
	q.Limit = 10
	writeTranscript(t, src, append(bytes.Clone(data), data...))
	check(1, CommandCoverage{Candidates: 3, Compared: 2, Unsupported: 1})
	// An edit after the matching result invalidates the entire prefix.
	writeTranscript(t, src, bytes.ReplaceAll(data, []byte("still needed"), []byte("never needed")))
	check(0, CommandCoverage{Candidates: 3, Changed: 2, Unsupported: 1})
	if err := os.Remove(src.Path); err != nil {
		t.Fatal(err)
	}
	check(0, CommandCoverage{Candidates: 3, Unavailable: 2, Unsupported: 1})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := s.SearchCommand(canceled, q, cmd); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search: %v", err)
	}
	entries, err := os.ReadDir(store)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(store, entry.Name()))
		if err != nil || bytes.Contains(raw, []byte(cmd)) || bytes.Contains(raw, []byte("TestSessionExpiry")) {
			t.Fatalf("payload privacy check failed for %s: %v", entry.Name(), err)
		}
	}
}
