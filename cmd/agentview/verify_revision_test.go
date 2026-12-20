package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyCommandComparesChildOnly(t *testing.T) {
	const status = "git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none"
	const sha = "0123456789012345678901234567890123456789"
	const clean = "# branch.oid " + sha + "\n# branch.head private-branch\n"
	dir := t.TempDir()
	tool := func(id, cmd, out string) string {
		args, _ := json.Marshal(map[string]string{"cmd": cmd})
		result, _ := json.Marshal(map[string]any{"exit_code": 0, "output": out})
		return fmt.Sprintf(`{"type":"response_item","payload":{"type":"function_call","call_id":%q,"name":"exec_command","arguments":%q}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":%q,"output":%q}}
`, id, args, id, result)
	}
	write := func(name, data string) string {
		path := filepath.Join(dir, name+".jsonl")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	parent := write("parent", `{"type":"session_meta","payload":{"id":"p","cwd":"/private/worktree"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"launch","name":"spawn_agent","arguments":"{\"message\":\"Check\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"launch","output":"{\"agent_id\":\"c\"}"}}
`+tool("parent-state", status, clean))
	for _, tt := range []struct{ label, state, want string }{
		{"clean", clean, "same_revision"},
		{"moved", strings.ReplaceAll(clean, sha, strings.Repeat("a", 40)), "different_revision"},
		{"dirty", clean + "? private-new-file\n", "unknown"},
	} {
		t.Run(tt.label, func(t *testing.T) {
			child := write("child", `{"type":"session_meta","payload":{"id":"c","cwd":"/private/worktree","parent_thread_id":"p"}}
`+tool("before", status, tt.state)+tool("test", "go test ./...", "ok  example/cart  0.01s\n")+tool("after", status, tt.state))
			args := []string{"--agent", "codex", "--file", parent, "--related", child, "--include-content"}
			raw := runVerifyCase(t, 0, append(args, "--json")...)
			var summary verifySummary
			if err := json.Unmarshal([]byte(raw), &summary); err != nil {
				t.Fatal(err)
			}
			if len(summary.Parent.Checks) != 0 || len(summary.Related) != 1 || len(summary.Related[0].Checks) != 1 {
				t.Fatalf("incorrect attribution: %s", raw)
			}
			rev := summary.Related[0].Checks[0].Revision
			if rev == nil || rev.Status != tt.want {
				t.Fatalf("revision: %s", raw)
			}
			txt := runVerifyCase(t, 0, args...)
			if !strings.Contains(txt, strings.ReplaceAll(tt.want, "_", " ")) {
				t.Fatalf("missing comparison: %s", txt)
			}
			for _, v := range []string{sha, "private-branch", "private-new-file", "private/worktree", "example/cart"} {
				if strings.Contains(txt+raw, v) {
					t.Errorf("leaked %q", v)
				}
			}
		})
	}
}
