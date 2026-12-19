//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// The export and both native transcripts must agree on identities and outcomes.
// The deliberately reused call ID alone cannot identify the right tool result.
func TestUnifiedDemoNativeEvidence(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "unified-demo")
	data, err := os.ReadFile(filepath.Join(root, "workflow.json"))
	if err != nil {
		t.Fatal(err)
	}
	var trace struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					Attributes []struct {
						Key   string
						Value struct{ StringValue string }
					}
					Status struct{ Code int }
				}
			}
		}
	}
	if err := json.Unmarshal(data, &trace); err != nil {
		t.Fatal(err)
	}
	if len(trace.ResourceSpans) != 1 || len(trace.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatal("expected the bundled single-scope trace")
	}
	for _, tc := range []struct {
		agent, dir, session, tool, outcome string
		status                             int
	}{
		{"codex", "sessions", "demo-codex-build", "exec_command", "failure", 2},
		{"claude", "projects", "demo-claude-review", "Read", "success", 1},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), operationDeadline)
			defer cancel()
			cmd := exec.CommandContext(ctx, agentviewBinary, "inspect", "--agent", tc.agent,
				"--dir", filepath.Join(root, tc.agent, tc.dir), "--format", "jsonl")
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var requests, results []observe.Event
			for line := range bytes.Lines(out) {
				var e observe.Event
				if err := json.Unmarshal(line, &e); err != nil {
					t.Fatal(err)
				}
				if e.ContentCaptured || e.Content != "" || e.UninterpretedRecord() {
					t.Fatalf("unexpected metadata-only event %s", line)
				}
				switch e.Kind {
				case "tool.requested":
					requests = append(requests, e)
				case "tool.result":
					results = append(results, e)
				}
			}
			if len(requests) != 1 || len(results) != 1 {
				t.Fatalf("expected one request and one result, got %d and %d", len(requests), len(results))
			}
			req, result := requests[0], results[0]
			if req.Agent != tc.agent || req.SessionID != tc.session || req.ToolCallID != "call-01" || req.ToolName != tc.tool ||
				result.SessionKey == "" || req.SessionKey != result.SessionKey || req.ToolCallID != result.ToolCallID ||
				result.Call == nil || result.Call.Status != "paired" || result.Call.Request == nil || result.Call.Request.ID != req.ID ||
				result.Outcome == nil || result.Outcome.Status != tc.outcome {
				t.Fatalf("unexpected native tool evidence: %s", out)
			}

			matches := 0
			for _, span := range trace.ResourceSpans[0].ScopeSpans[0].Spans {
				attrs := make(map[string]string)
				for _, a := range span.Attributes {
					attrs[a.Key] = a.Value.StringValue
				}
				if attrs["agentview.source"] == req.Agent && attrs["gen_ai.conversation.id"] == req.SessionID &&
					attrs["gen_ai.operation.name"] == "execute_tool" && attrs["gen_ai.tool.call.id"] == req.ToolCallID &&
					attrs["gen_ai.tool.name"] == req.ToolName && span.Status.Code == tc.status {
					matches++
				}
			}
			if matches != 1 {
				t.Fatalf("expected one trace reference matching %s, got %d", tc.tool, matches)
			}
		})
	}
}
