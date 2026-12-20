package observe

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Successful Claude edits carry no is_error flag. ResultFilePath records only
// that the record-level toolUseResult names a file, for a single result block.
func TestClaudeResultFilePath(t *testing.T) {
	block := map[string]any{"type": "tool_result", "tool_use_id": "e1", "content": "Synthetic edit result."}
	for _, tc := range []struct {
		name   string
		result any
		blocks []any
		want   bool
	}{
		{"object with filePath", map[string]any{"filePath": "/demo/x.go", "structuredPatch": []any{}}, []any{block}, true},
		{"empty filePath", map[string]any{"filePath": ""}, []any{block}, false},
		{"filePath not a string", map[string]any{"filePath": 7}, []any{block}, false},
		{"string result", "Error: synthetic failure", []any{block}, false},
		{"no result", nil, []any{block}, false},
		{"two result blocks", map[string]any{"filePath": "/demo/x.go"}, []any{block, map[string]any{"type": "tool_result", "tool_use_id": "e2", "content": "x"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := map[string]any{"type": "user", "sessionId": "s", "message": map[string]any{"role": "user", "content": tc.blocks}}
			if tc.result != nil {
				row["toolUseResult"] = tc.result
			}
			raw, _ := json.Marshal(row)
			for _, capture := range []bool{true, false} {
				n, _ := NewNormalizer("claude", capture)
				events := n.Normalize(Record{Source: Source{Generation: 1}, Data: raw}, time.Time{})
				got := false
				for _, e := range events {
					got = got || e.ResultFilePath
				}
				if got != tc.want || events[0].IsError != nil || events[0].Kind != "tool.result" {
					t.Fatalf("capture=%v: %+v", capture, events)
				}
				if out, _ := json.Marshal(events[0]); strings.Contains(string(out), "ResultFilePath") {
					t.Fatalf("field exported: %s", out)
				}
			}
		})
	}
}

// Attachment subtypes are exposed to verify without changing the normalized
// kind or native type; the edited file path needs content capture.
func TestClaudeAttachmentSubtype(t *testing.T) {
	for _, capture := range []bool{true, false} {
		n, _ := NewNormalizer("claude", capture)
		raw := []byte(`{"type":"attachment","sessionId":"s","attachment":{"type":"edited_text_file","filename":"/demo/x.go","snippet":"synthetic"}}`)
		e := n.Normalize(Record{Source: Source{Generation: 1}, Data: raw}, time.Time{})[0]
		wantPath := ""
		if capture {
			wantPath = "/demo/x.go"
		}
		if e.Kind != "record.unsupported" || e.NativeType != "attachment" || e.NativeSubtype != "edited_text_file" || e.ChangedFilePath != wantPath || e.Content != "" {
			t.Fatalf("capture=%v: %+v", capture, e)
		}
		raw = []byte(`{"type":"attachment","sessionId":"s","attachment":{"type":"date","date":"2026-12-01"}}`)
		if e := n.Normalize(Record{Source: Source{Generation: 1, Offset: 100}, Data: raw}, time.Time{})[0]; e.Kind != "record.unsupported" || e.NativeSubtype != "date" || e.ChangedFilePath != "" {
			t.Fatalf("date attachment: %+v", e)
		}
	}
}

func TestVerifyCodexSettingsMoveIsPrivate(t *testing.T) {
	for _, capture := range []bool{true, false} {
		n, err := NewNormalizer("codex", capture)
		if err != nil {
			t.Fatal(err)
		}
		n.Normalize(Record{Source: Source{Generation: 1}, Data: []byte(`{"type":"session_meta","payload":{"id":"s","cwd":"/original"}}`)}, time.Time{})
		for i, dir := range []string{"/original", "/moved", ""} {
			raw := []byte(`{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"cwd":"` + dir + `"}}}`)
			e := n.Normalize(Record{Source: Source{Generation: 1, Offset: int64(100 * (i + 1))}, Data: raw}, time.Time{})[0]
			if e.WorkingDirectoryChanged != (i == 1) || e.Kind != "record.unsupported" {
				t.Fatalf("%q: %+v", dir, e)
			}
			out, err := json.Marshal(e)
			if err != nil || strings.Contains(string(out), "/moved") || strings.Contains(string(out), "WorkingDirectoryChanged") {
				t.Errorf("settings leaked: %s", out)
			}
		}
		n.Close()
	}
}
