package audit

import (
	"context"
	"path/filepath"
	"testing"
)

func TestReadSessionMetadataOnlyProviders(t *testing.T) {
	for _, tc := range []struct{ agent, file, session, tool, check string }{
		{"claude", "../../testdata/claude.synthetic.jsonl", "claude-example", "Bash", "failed"},
		{"codex", "../../testdata/codex.synthetic.jsonl", "codex-thread-example", "exec_command", "unknown"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			path, err := filepath.Abs(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			s, err := ReadSession(context.Background(), tc.agent, path, tc.session)
			if err != nil {
				t.Fatal(err)
			}
			foundRequest, foundResult := false, false
			for _, e := range s.Events {
				if e.Tool == tc.tool && e.Check == "" {
					foundRequest = true
				}
				if e.Tool == tc.tool && e.Check == tc.check {
					foundResult = true
				}
			}
			if !foundRequest || !foundResult || s.Positions == 0 {
				t.Fatalf("missing projected request/result: %+v", s)
			}
		})
	}
}

func TestReadSessionRejectsWrongIdentityAndProvider(t *testing.T) {
	path, _ := filepath.Abs("../../testdata/claude.synthetic.jsonl")
	if _, err := ReadSession(context.Background(), "claude", path, "not-this-session"); err == nil {
		t.Fatal("expected exact identity rejection")
	}
	if _, err := ReadSession(context.Background(), "copilot", path, "claude-example"); err == nil {
		t.Fatal("expected provider rejection")
	}
}
