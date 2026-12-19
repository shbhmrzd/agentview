package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestCopilotHistoryParticipantScopeAndRevalidation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "copilot-interleaved")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "events.jsonl")
	data, err := os.ReadFile("../../testdata/copilot-interleaved.synthetic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Options{Roots: []Root{{Agent: "copilot", Path: root}}, IncludeContent: true, Poll: time.Second, MaxRecordBytes: 4096}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Apply(observe.Event{Agent: "copilot", Source: observe.Source{Path: path, Generation: 1}})
	get := func(endpoint, query string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", "http://"+s.authority+"/api/"+endpoint+"?id="+sourceID("copilot", path)+query, nil)
		req.Header.Set("Authorization", "Bearer "+s.token)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s status %d: %s", endpoint, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	history := func(query string) []Entry {
		t.Helper()
		var page historyPage
		if err := json.Unmarshal(get("history", query, 200), &page); err != nil {
			t.Fatal(err)
		}
		return page.Events
	}
	var lane string
	for _, e := range history("") {
		if e.NativeAgentID == "child-1" && e.Kind == "tool.result" {
			lane = e.Participant
		}
	}
	if lane == "" || lane == "root" || lane == "unknown" || strings.Contains(lane, "child-1") {
		t.Fatal("missing child navigation key")
	}
	for _, q := range []string{"&call=same", "&after_call=same", "&call=same&participant=unknown", "&participant=child-1", "&kind=outline"} {
		get("history", q, 400)
	}
	for _, tc := range []struct{ key, tool, content string }{{"root", "task", "SYNTHETIC_ROOT"}, {lane, "view", "SYNTHETIC_CHILD"}} {
		rows := history("&participant=" + tc.key + "&kind=tool.result&call=same")
		if len(rows) != 1 || rows[0].Tool != tc.tool || rows[0].Request == nil || rows[0].Request.Participant != tc.key {
			t.Fatalf("wrong request: %+v", rows)
		}
		rows = history("&participant=" + tc.key + "&after_call=same")
		if len(rows) != 1 || rows[0].Content != tc.content {
			t.Fatalf("wrong reply: %+v", rows)
		}
	}
	export := get("export", "", 200)
	for _, secret := range []string{"copilot-interleaved", "child-1", "SYNTHETIC_", "same", root} {
		if bytes.Contains(export, []byte(secret)) {
			t.Fatalf("unredacted export: %s", secret)
		}
	}
	calls := map[string]string{}
	replies := 0
	for _, line := range bytes.Split(bytes.TrimSpace(export), []byte("\n")) {
		var e struct {
			Kind, Participant string
			CallID            string   `json:"call_id"`
			PrecedingCalls    []string `json:"preceding_calls"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		if e.Kind == "tool.result" {
			calls[e.Participant] = e.CallID
		}
		if len(e.PrecedingCalls) > 0 {
			replies++
			if calls[e.Participant] == "" || e.PrecedingCalls[0] != calls[e.Participant] {
				t.Fatal("alias escaped participant scope")
			}
		}
	}
	distinct := map[string]bool{}
	for _, call := range calls {
		distinct[call] = true
	}
	if len(calls) != 2 || len(distinct) != 2 || replies != 2 {
		t.Fatal("lost actor/call distinctions during export")
	}

	replaced := bytes.Replace(data, []byte("copilot-interleaved"), []byte("other"), 1)
	if err := os.WriteFile(path, replaced, 0600); err != nil {
		t.Fatal(err)
	}
	get("history", "", 409)
	invalid := get("export", "", 200)
	if !bytes.Contains(invalid, []byte(`"complete":false`)) || bytes.Contains(invalid, []byte(`"type":"event"`)) {
		t.Fatalf("unverified replacement exported: %s", invalid)
	}
}

func TestCopilotStoreBoundsAndMetadata(t *testing.T) {
	s := NewStore(false)
	path := "/test/session/events.jsonl"
	e := observe.Event{Agent: "copilot", SessionID: "session", Kind: "session.metadata", Source: observe.Source{Path: path, Generation: 1},
		AgentContext: observe.AgentContext{Model: "root-only"}}
	s.Apply(e)
	e.AgentContext = observe.AgentContext{}
	e.Kind = "message.assistant"
	e.ObservationPhase = "update"
	e.Content, e.ContentCaptured = "PRIVATE", true
	for i := 0; i < 40; i++ {
		e.NativeAgentID = fmt.Sprintf("child-%d", i)
		s.Apply(e)
	}
	replay := true
	e.NativeAgentID = "root"
	e.CheckpointReplay = &replay
	s.Apply(e)
	e.Call = &observe.CallEvidence{Status: "paired", Request: &observe.Event{Kind: "tool.requested", Content: "PRIVATE", ContentCaptured: true}}
	e.Kind = "tool.result"
	s.Apply(e)
	session, live, _ := s.Session(sourceID("copilot", path))
	if len(session.Participants) != 32 || !session.ParticipantsLimited || session.Context.Model != "root-only" || session.Metrics.Messages != 40 {
		t.Fatalf("participant limit, replay or root context changed: %+v", session)
	}
	if !live[40].CheckpointReplay || live[40].Participant == "root" || live[41].Request.Content != "" || live[41].Request.Captured {
		t.Fatal("replay marker, root identity or content policy violated")
	}
	if len(s.Snapshot().Sessions[0].Participants) != 0 {
		t.Fatal("full participant list included in every inventory refresh")
	}
	s.Apply(observe.Event{Agent: "copilot", Source: observe.Source{Path: path, Generation: 2}, Kind: "source.truncated"})
	fresh, _, _ := s.Session(sourceID("copilot", path))
	if fresh.ParticipantsLimited || len(fresh.Participants) != 0 || fresh.Context.Model != "" {
		t.Fatal("generation change retained participants or root metadata")
	}
}

func TestCopilotHeaderCoverageIndependentOfRootHealth(t *testing.T) {
	s := NewStore(false)
	e := observe.Event{Agent: "copilot", Source: observe.Source{Path: "/sessions"}}
	for _, kind := range []string{"directory.copilot_coverage", "directory.limit", "directory.ready", "directory.recovered"} {
		e.Kind, e.Detail = kind, kind
		s.Apply(e)
		root := s.Snapshot().Roots[0]
		if root.Coverage != "directory.copilot_coverage" {
			t.Fatal("lost skip counts")
		}
		if kind == "directory.ready" && root.Status != "degraded" {
			t.Fatal("lost scan failure")
		}
		if kind == "directory.recovered" && root.Status != "watching" {
			t.Fatal("failed to recover")
		}
	}
}
