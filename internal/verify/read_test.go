package verify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestReadSnapshotLimits(t *testing.T) {
	// The last record may be the only evidence of a later edit. Reading just
	// the earlier records on a budget overrun would produce a stale report.
	data := `{"type":"session_meta","payload":{"id":"demo","cwd":"/project"}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"private reply"}}` + "\n" +
		`{"unfinished":`
	path := filepath.Join(t.TempDir(), "snapshot.jsonl")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(maxBytes, maxEvents int) ([]observe.Event, error) {
		r, err := observe.NewReader(path, 1024, 16)
		if err != nil {
			t.Fatal(err)
		}
		r.Freeze()
		n, err := observe.NewNormalizer("codex", true)
		if err != nil {
			t.Fatal(err)
		}
		defer n.Close()
		return readEvents(context.Background(), r, n, int64(maxBytes), maxEvents)
	}
	for _, limits := range [][2]int{{len(data) - 1, 3}, {len(data), 2}, {16, 3}, {len(data), 1}} {
		if events, err := read(limits[0], limits[1]); err == nil || events != nil {
			t.Fatalf("limits %v returned %d events, %v", limits, len(events), err)
		}
	}
	events, err := read(len(data), 3)
	if err != nil || len(events) != 3 || events[1].Content != "private reply" || events[2].Kind != "record.incomplete" {
		t.Fatalf("expected message and incomplete tail at exact limits, got %d events, %v", len(events), err)
	}
	report, err := json.Marshal(Analyze(events))
	if err != nil || strings.Contains(string(report), "private reply") {
		t.Fatalf("private reply in report or encode failure: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if events, err := ReadSource(ctx, "codex", path, 1024, "local"); !errors.Is(err, context.Canceled) || events != nil {
		t.Fatalf("cancellation returned %d events, %v", len(events), err)
	}
}

func TestAmbiguousEvidenceNeverEstablishesPass(t *testing.T) {
	// The first native pair alone would appear successful in a streaming
	// normalizer. The full file can reveal a reused ID or a conflicting result.
	request := `{"type":"assistant","sessionId":"a","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","id":"x","input":{"command":"go test ./..."}}]}}`
	result := `{"type":"user","sessionId":"a","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","is_error":false,"content":"ok  example/p  0.01s"}]}}`
	for name, records := range map[string][]string{
		"duplicate result":   {request, result, result},
		"duplicate request":  {request, result, request},
		"failed package":     {request, strings.Replace(result, "0.01s", `0.01s\nFAIL  example/q  0.01s`, 1)},
		"no package summary": {request, strings.Replace(result, "ok  example/p  0.01s", "ok copying output", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "claude.jsonl")
			if err := os.WriteFile(path, []byte(strings.Join(records, "\n")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			events, err := ReadSource(context.Background(), "claude", path, 1024, "local")
			if err != nil {
				t.Fatal(err)
			}
			r := Analyze(events)
			if len(r.Scopes) != 1 || r.Scopes[0].Status != OnlyAmbiguous || len(r.Gaps) == 0 {
				t.Fatalf("expected inconclusive report, got %+v", r.Scopes)
			}
		})
	}
}

// A single broad run can appear in every narrower package row. Exceeding
// the expansion budget must withhold the whole result, including the first
// successful check. Input and output limits protect different workloads.
func TestAnalysisLimitsWithholdPartialVerdicts(t *testing.T) {
	checks := func(n, distinct int) []observe.Event {
		var events []observe.Event
		flag := false
		for i := 0; i < n; i++ {
			pkg := "./..."
			if i < distinct {
				pkg = "./p" + strconv.Itoa(i)
			}
			req := observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", WorkingDirectory: "/project", ToolCallID: strconv.Itoa(i), ContentCaptured: true, Content: `{"command":"go test ` + pkg + `"}`, Source: observe.Source{Offset: int64(2 * i)}}
			result := observe.Event{Agent: "claude", Kind: "tool.result", ToolName: "Bash", ToolCallID: req.ToolCallID, IsError: &flag, ContentCaptured: true, Content: "ok  example/pkg  0.01s", Source: observe.Source{Offset: int64(2*i + 1)}, Call: &observe.CallEvidence{Status: "paired", Request: &req}}
			events = append(events, req, result)
		}
		return events
	}
	if r := Analyze(checks(maxChecks, 0)); len(r.Scopes) != 1 || len(r.Scopes[0].Checks) != maxChecks || r.Scopes[0].Status != PassingNoEditRecorded {
		t.Fatal("exact check limit withheld a complete snapshot")
	}
	script := observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "exec", ContentCaptured: true, Source: observe.Source{Offset: 10}}
	large := script
	large.Content = strings.Repeat(" ", maxToolInput+1)
	script.Content = strings.Repeat("await tools.exec_command({cmd:'go test ./...'});\n", 65)
	gaps := make([]observe.Event, maxGaps+1)
	for i := range gaps {
		gaps[i] = observe.Event{Kind: "record.invalid", Source: observe.Source{Offset: int64(i)}}
	}
	for name, events := range map[string][]observe.Event{
		"distinct scopes":         checks(maxScopes+1, maxScopes+1),
		"checks":                  checks(maxChecks+1, 0),
		"projected across scopes": checks(100, 50),
		"tool calls in a script":  append(checks(1, 0), script),
		"input is too large":      append(checks(1, 0), large),
		"gaps":                    gaps,
	} {
		t.Run(name, func(t *testing.T) {
			r := Analyze(events)
			if len(r.Gaps) != 1 || r.Gaps[0].Type != "analysis_limit" || r.Gaps[0].HighlightedCount != 1 || !strings.Contains(r.Gaps[0].Items[0].Detail, name) || len(r.Scopes) != 0 || len(r.Edits) != 0 || r.LastEdit != nil || r.NoCheckAfterLastEdit {
				t.Fatalf("limit failed, got %d scopes and %d gaps", len(r.Scopes), len(r.Gaps))
			}
			var out strings.Builder
			if err := WriteText(&out, r); err != nil || !strings.Contains(out.String(), "Analysis limit reached") || strings.Contains(out.String(), "no recognized") {
				t.Fatalf("misleading limit message %q, %v", out.String(), err)
			}
		})
	}
}

func readCodexChecks(t *testing.T, rows ...string) Report {
	t.Helper()
	data := `{"type":"session_meta","payload":{"id":"demo","cwd":"/project"}}` + "\n" + strings.Join(rows, "\n") + "\n"
	file := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	events, err := ReadSource(context.Background(), "codex", file, 4096, "local")
	if err != nil {
		t.Fatal(err)
	}
	return Analyze(events)
}

func codexCheck(id, args, result string) string {
	a, _ := json.Marshal(args)
	r, _ := json.Marshal(result)
	return `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"` + id + `","arguments":` + string(a) + `}}` + "\n" + `{"type":"response_item","payload":{"type":"function_call_output","call_id":"` + id + `","output":` + string(r) + `}}`
}

func TestProcessContradictions(t *testing.T) {
	args := `{"cmd":"go test ./..."}`
	pass := `{"exit_code":0,"output":"ok  cart  0.01s"}`
	for name, row := range map[string]string{
		"running session":          codexCheck("x", args, `{"session_id":42,"exit_code":0,"output":"ok  cart  0.01s"}`),
		"duplicate exit":           codexCheck("x", args, `{"exit_code":2,"exit_code":0,"output":"ok  cart  0.01s"}`),
		"duplicate command":        codexCheck("x", `{"cmd":"echo failure","cmd":"go test ./..."}`, pass),
		"duplicate textual header": codexCheck("x", args, "Exit code: 0\nExit code: 1\nOutput:\nok  cart  0.01s\n"),
		"json package failure":     codexCheck("x", `{"cmd":"go test -json ./..."}`, `{"exit_code":0,"output":"{\"Action\":\"output\",\"Output\":\"ok  cart  0.01s\\n\"}\n{\"Action\":\"fail\",\"Package\":\"cart\"}"}`),
	} {
		t.Run(name, func(t *testing.T) {
			r := readCodexChecks(t, row)
			if len(r.Gaps) == 0 || len(r.Scopes) > 0 && r.Scopes[0].Status != OnlyAmbiguous {
				t.Fatalf("unexpectedly accepted: %+v", r.Scopes)
			}
		})
	}
}

func TestTurnAndScopeDoNotSupersedeFailure(t *testing.T) {
	args := `{"cmd":"go test ./..."}`
	fail := `{"exit_code":1,"output":"FAIL"}`
	pass := `{"exit_code":0,"output":"ok  cart  0.01s\n?  nested/app  [no test files]"}`
	r := readCodexChecks(t, codexCheck("first", args, fail), `{"type":"turn_context","payload":{"cwd":"/other"}}`, codexCheck("next", args, pass))
	if len(r.Scopes) != 2 || r.Scopes[0].Scope.Workdir != "/project" || r.Scopes[0].Status != FailingLatest || r.Scopes[1].Scope.Workdir != "/other" || r.Scopes[1].Status != PassingNoEditRecorded {
		t.Fatalf("wrong directory/result: %+v", r.Scopes)
	}
	r = readCodexChecks(t, codexCheck("first", `{"cmd":"go test -run TestX ./nested/app"}`, fail), codexCheck("next", args, pass))
	if len(r.Scopes) != 2 || r.Scopes[0].Status != FailingLatest || len(r.Scopes[0].Checks) != 2 || !r.Scopes[0].Checks[0].Latest || !r.Scopes[0].Checks[1].ViaBroaderScope {
		t.Fatalf("narrow failure lost: %+v", r.Scopes)
	}
}
