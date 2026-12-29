package dashboard

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

const (
	lookupMeta    = `{"type":"session_meta","payload":{"id":"native-session"}}` + "\n"
	lookupRequest = `{"type":"response_item","payload":{"type":"function_call","call_id":"call-1","name":"exec_command","arguments":"SECRET_REQUEST"}}` + "\n"
	lookupResult  = `{"type":"response_item","payload":{"type":"function_call_output","call_id":"call-1","output":{"exit_code":1,"output":"SECRET_RESPONSE"}}}` + "\n"
	lookupCodex   = lookupMeta + lookupRequest + lookupResult
	lookupClaude  = `{"type":"assistant","sessionId":"native-session","message":{"content":[{"type":"text","text":"other"},{"type":"tool_use","id":"call-1","name":"Read","input":{"path":"SECRET_REQUEST"}}]}}
{"type":"user","sessionId":"native-session","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"SECRET_RESPONSE","is_error":false}]}}
`
)

func lookupFixture(t *testing.T, agent, text string, content bool) (*Server, Session, url.Values) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "rollout-demo.jsonl")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Options{Roots: []Root{{Agent: agent, Path: root}}, IncludeContent: content, Poll: time.Second, MaxRecordBytes: observe.DefaultMaxRecordBytes}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d, err := observe.NewDirectory(observe.DirectoryOptions{Agent: agent, Root: root, History: "all", Inspect: true, MaxRecordBytes: s.options.MaxRecordBytes, Normalizer: observe.NormalizerOptions{IncludeContent: content}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RunBatches(t.Context(), time.Second, func(events []observe.Event) error {
		s.Store.ApplyBatch(events)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	item, _, ok := s.Store.Session(sourceID(agent, path))
	if !ok {
		t.Fatal("fixture source missing from store")
	}
	return s, item, url.Values{}
}

func TestFailureHistoryReferences(t *testing.T) {
	for _, agent := range []string{"codex", "claude"} {
		t.Run(agent, func(t *testing.T) {
			first := lookupRequest + lookupResult
			start := lookupMeta
			if agent == "claude" {
				start = ""
				first = strings.Replace(lookupClaude, "false", "true", 1)
			}
			again := strings.ReplaceAll(first, "call-1", "call-2")
			data := start + first + again
			s, source, _ := lookupFixture(t, agent, data, false)
			filtered := outlineRequest(t, s, "kind=recorded-failures", 200)
			if len(filtered.Events) != 2 || len(filtered.Events[0].FailureRef) != 32 || filtered.Events[0].FailureRef == filtered.Events[1].FailureRef {
				t.Fatal("expected two distinct failure references")
			}
			check := func(query string) []Entry {
				t.Helper()
				page := outlineRequest(t, s, query, 200)
				raw, err := json.Marshal(page)
				if err != nil || bytes.Contains(raw, []byte("SECRET_")) || page.OwnerConflict || page.Searching {
					t.Fatal("trace must stay unfiltered, scoped and metadata-only")
				}
				var tools []Entry
				for _, e := range page.Events {
					if strings.HasPrefix(e.Kind, "tool.") {
						tools = append(tools, e)
					}
				}
				if len(tools) < 4 {
					t.Fatal("missing tool evidence")
				}
				return tools
			}
			plain := check("")
			search := outlineRequest(t, s, "kind=failures", 200)
			if plain[0].InputGroup != "" || plain[1].FailureRef != filtered.Events[0].FailureRef ||
				len(search.Events) != 2 || search.Events[0].FailureRef != plain[1].FailureRef {
				t.Fatal("missing failure action or unexpected input grouping outside the trace")
			}
			trace := check("consequences=1")
			if len(trace[0].InputGroup) != 32 || trace[0].InputGroup != trace[2].InputGroup || trace[1].InputGroup != "" ||
				trace[1].FailureRef != filtered.Events[0].FailureRef || trace[3].FailureRef != filtered.Events[1].FailureRef {
				t.Fatal("wrong grouping or correlation across independent reads")
			}
			other := strings.ReplaceAll(strings.ReplaceAll(first, "call-1", "call-3"), "SECRET_REQUEST", "SECRET_CHANGED")
			if err := os.WriteFile(source.Path, []byte(data+other), 0600); err != nil {
				t.Fatal(err)
			}
			appended := check("consequences=1")
			if appended[1].FailureRef != trace[1].FailureRef || appended[0].InputGroup == trace[0].InputGroup ||
				len(appended) != 6 || appended[0].InputGroup == appended[4].InputGroup {
				t.Fatal("append changed reference, or tags reused across reads or inputs")
			}
			if err := os.WriteFile(source.Path, []byte(strings.Replace(data, "SECRET_REQUEST", "SECRET_CHANGED", 1)), 0600); err != nil {
				t.Fatal(err)
			}
			if check("consequences=1")[3].FailureRef == trace[3].FailureRef {
				t.Fatal("same-size prefix rewrite must invalidate a later reference")
			}
		})
	}
}

func TestFailureHistoryAcrossPages(t *testing.T) {
	gap := strings.Repeat(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"progress"}}`+"\n", 215)
	data := lookupCodex + gap + strings.ReplaceAll(lookupRequest+lookupResult, "call-1", "call-2")
	s, source, _ := lookupFixture(t, "codex", data, true)
	first := outlineRequest(t, s, "consequences=1", 200)
	if first.Next == "" {
		t.Fatal("expected pagination")
	}
	second := outlineRequest(t, s, "cursor="+first.Next, 200)
	var groups, refs []string
	for _, page := range []historyPage{first, second} {
		for _, e := range page.Events {
			if e.InputGroup != "" {
				groups = append(groups, e.InputGroup)
			}
			if e.FailureRef != "" {
				refs = append(refs, e.FailureRef)
			}
		}
	}
	filtered := outlineRequest(t, s, "kind=recorded-failures", 200)
	if len(groups) != 2 || groups[0] != groups[1] || len(refs) != 2 || refs[1] != filtered.Events[1].FailureRef {
		t.Fatal("page broke investigation continuity")
	}
	s.Store.Apply(observe.Event{Agent: "codex", Kind: "source.replaced", Source: observe.Source{Path: source.Path, ReaderID: source.ReaderID, Generation: source.Generation + 1}})
	if outlineRequest(t, s, "kind=recorded-failures", 200).Events[0].FailureRef == refs[0] {
		t.Fatal("reference survived source replacement")
	}
	for _, query := range []string{"consequences=0", "consequences=1&kind=tool.", "consequences=1&consequences=1", "consequences=1&cursor=" + first.Next} {
		outlineRequest(t, s, query, 400)
	}
}

func TestFailureHistorySeparateBlocksAndBounds(t *testing.T) {
	data := `{"type":"user","sessionId":"native-session","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true},{"type":"tool_result","tool_use_id":"b","is_error":true}]}}` + "\n"
	s, _, _ := lookupFixture(t, "claude", data, false)
	events := outlineRequest(t, s, "kind=recorded-failures", 200).Events
	if len(events) != 2 || events[0].FailureRef == "" || events[0].FailureRef == events[1].FailureRef {
		t.Fatal("distinct results in one native row collapsed")
	}
	group := privateInputGroups()
	if group("tool", nil) != "" || group("tool", []byte("null")) != "" || group("tool", make([]byte, 256*1024+1)) != "" ||
		group("first", []byte("{}")) == group("other", []byte("{}")) {
		t.Fatal("invalid input groups")
	}
}

// One tree can finish more reads than the registry holds. The source
// history behind the dialog must still be able to advance afterwards.
func TestFailureTreePreservesActiveHistory(t *testing.T) {
	rows := strings.Repeat(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"progress"}}`+"\n", 225)
	s, _, _ := lookupFixture(t, "codex", lookupCodex+rows, true)
	history := outlineRequest(t, s, "", 200)
	if history.Next == "" {
		t.Fatal("expected more history")
	}
	for i := 0; i < 12; i++ {
		page := outlineRequest(t, s, "consequences=1", 200)
		var cursor string
		for page.Next != "" {
			cursor = page.Next
			page = outlineRequest(t, s, "cursor="+cursor, 200)
		}
		if retry := outlineRequest(t, s, "cursor="+cursor, 200); retry.ReadAt != page.ReadAt || retry.Page != page.Page {
			t.Fatal("last trace page could not be retried")
		}
	}
	if len(s.histories) > 8 {
		t.Fatal("history registry exceeded its limit")
	}
	next := outlineRequest(t, s, "cursor="+history.Next, 200)
	if next.Page != 2 || history.ReadAt != next.ReadAt || len(next.Events) == 0 {
		t.Fatal("tree reads displaced the original history")
	}
}
