package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewPassingByEdit(t *testing.T) {
	repo, root := initReviewRepo(t)
	const check = `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"test","arguments":"{\"cmd\":\"pytest tests/PRIVATE_CASE.py\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"test","output":"{\"exit_code\":0,\"output\":\"=== 6 passed in 0.12s ===\"}"}}
`
	const edit = `{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"patch","input":"*** Begin Patch\n*** Update File: app.py\n@@\n-x = 1\n+x = 2\n*** End Patch"}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"patch","output":"{\"exit_code\":0,\"output\":\"Success\"}"}}
`
	write := func(dir, id, parent, records string) {
		t.Helper()
		header := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":` + jsonQuote(repo) + `,"parent_thread_id":"` + parent + `"}}`
		if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(header+"\n"+records), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, parent, child  string
		after, noEdit, stale int
		wantText             string
	}{
		{"test only", check, "", 0, 1, 0, "1 check (1 passing with no edit recorded"},
		{"post edit", edit + check, "", 1, 0, 0, "1 check (1 passing after edit"},
		{"stale", check + edit, "", 0, 0, 1, "0 passing · 1 stale"},
		{"mixed", edit + check, check, 1, 1, 0, "2 checks (1 passing after edit · 1 passing with no edit recorded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(root, tc.name)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			write(dir, "parent", "", tc.parent)
			if tc.child != "" {
				write(dir, "child", "parent", tc.child)
			}
			review := func(flags ...string) string {
				t.Helper()
				var out, stderr bytes.Buffer
				args := []string{"review", "--repo", repo, "--agent", "codex", "--dir", dir, "--include-content", "--require-clean"}
				wantExit := 0
				if tc.stale > 0 {
					wantExit = 3
				}
				if code := run(t.Context(), append(args, flags...), &out, &stderr); code != wantExit {
					t.Fatalf("exit %d, want %d: %s %s", code, wantExit, &out, &stderr)
				}
				if strings.Contains(out.String(), "PRIVATE_CASE") {
					t.Fatal("review disclosed a test selector")
				}
				return out.String()
			}
			var report struct {
				Verification struct {
					Legacy int            `json:"passing_after_edit"`
					Timing map[string]int `json:"passing_by_edit"`
					Stale  int            `json:"stale_checks"`
				} `json:"verification"`
			}
			if err := json.Unmarshal([]byte(review("--json")), &report); err != nil {
				t.Fatal(err)
			}
			v := report.Verification
			if v.Legacy != tc.after+tc.noEdit || v.Stale != tc.stale || len(v.Timing) != 2 ||
				v.Timing["after_last_edit"] != tc.after || v.Timing["no_edit_recorded"] != tc.noEdit {
				t.Errorf("incorrect pass timing: %+v", v)
			}
			if text := review(); !strings.Contains(text, tc.wantText) {
				t.Errorf("missing %q: %s", tc.wantText, text)
			}
		})
	}
}
