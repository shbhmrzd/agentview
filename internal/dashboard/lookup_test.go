package dashboard

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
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

// An inspect run captures the same directory events as Watch, without racing
// the test when we simulate a rewrite between polls.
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
	if !ok || item.Status != "watching" {
		t.Fatalf("source unavailable: %v", item.Status)
	}
	query := url.Values{"id": {item.ID}, "reader": {item.ReaderID}, "generation": {"1"}, "call": {fmt.Sprintf("%x", sha256.Sum256([]byte("call-1")))}}
	return s, item, query
}

func checkLookup(t *testing.T, s *Server, params url.Values, code int, status string) investigationResult {
	t.Helper()
	r := httptest.NewRequest("GET", "http://"+s.authority+"/api/investigation?"+params.Encode(), nil)
	if code != 401 {
		r.Header.Set("Authorization", "Bearer "+s.token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body.String())
	}
	var result investigationResult
	if code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != status {
			t.Fatalf("got status %q, want %q: %s", result.Status, status, w.Body.String())
		}
		if status != "matched" && (result.Detail == "" || result.Request != nil || result.Result != nil) {
			t.Fatal("gap omitted a reason or included unverified data")
		}
	}
	if (status != "matched" || !s.options.IncludeContent) && strings.Contains(w.Body.String(), "SECRET_") {
		t.Fatal("leaked payload")
	}
	if s.evidenceBudget.Used() != 0 {
		t.Fatal("lookup leaked correlation state")
	}
	return result
}

func TestInvestigationPairs(t *testing.T) {
	for agent, source := range map[string]string{"codex": lookupCodex, "claude": lookupClaude} {
		for _, content := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/content-%t", agent, content), func(t *testing.T) {
				s, item, q := lookupFixture(t, agent, source, content)
				r := checkLookup(t, s, q, 200, "matched")
				if r.Request == nil || r.Result == nil || r.Result.CorrelationStatus != "paired" || r.Result.Request != nil ||
					r.Request.Kind != "tool.requested" || r.Result.Kind != "tool.result" || r.Result.Tool != r.Request.Tool ||
					r.Result.Error != (agent == "codex") || r.Request.Source.Offset >= r.Result.Source.Offset ||
					r.Result.Source.ReaderID == item.ReaderID || r.Request.Source.ReaderID != r.Result.Source.ReaderID {
					t.Fatalf("bad matched evidence: %+v", r)
				}
				if r.Request.Captured != content || r.Result.Captured != content ||
					strings.Contains(r.Request.Content, "SECRET_REQUEST") != content || strings.Contains(r.Result.Content, "SECRET_RESPONSE") != content {
					t.Fatal("unexpected content projection")
				}
				q.Set("call", fmt.Sprintf("%x", sha256.Sum256([]byte("call-2"))))
				checkLookup(t, s, q, 200, "missing")
			})
		}
	}
}

func TestInvestigationGaps(t *testing.T) {
	inherited := `{"type":"session_meta","payload":{"id":"child","subagent_history_start_ordinal":3}}` + "\n" +
		strings.Replace(lookupRequest, `"type":`, `"ordinal":1,"type":`, 1) +
		strings.Replace(lookupResult, `"type":`, `"ordinal":2,"type":`, 1)
	for _, tc := range []struct{ name, agent, text, status string }{
		{"orphan", "codex", lookupMeta + lookupResult, "incomplete"},
		{"reversed", "codex", lookupMeta + lookupResult + lookupRequest, "incomplete"},
		{"later reuse", "codex", lookupCodex + strings.Repeat(`{"type":"response_item","payload":{"type":"reasoning"}}`+"\n", 201) + lookupRequest, "ambiguous"},
		{"duplicate result", "codex", lookupCodex + lookupResult, "ambiguous"},
		{"inherited only", "codex", inherited, "missing"},
		{"uncertain ownership", "codex", inherited + lookupRequest + lookupResult, "incomplete"},
		{"oversized tail", "codex", lookupCodex + strings.Repeat("x", observe.DefaultMaxRecordBytes+1) + "\n", "incomplete"},
		{"incomplete tail", "codex", lookupCodex + `{"type":`, "incomplete"},
		{"unknown shape", "codex", lookupCodex + `{"type":"unknown","payload":{}}` + "\n", "incomplete"},
		{"extra owner", "codex", lookupCodex + strings.Replace(lookupMeta, "native-session", "elsewhere", 1), "ambiguous"},
		{"mixed sessions", "claude", lookupClaude + strings.ReplaceAll(lookupClaude, "native-session", "elsewhere"), "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, q := lookupFixture(t, tc.agent, tc.text, true)
			checkLookup(t, s, q, 200, tc.status)
		})
	}
}

func TestInvestigationIdentity(t *testing.T) {
	s, session, q := lookupFixture(t, "codex", lookupCodex, true)
	checkLookup(t, s, q, 401, "")
	q.Add("call", "another")
	checkLookup(t, s, q, 400, "")
	q.Set("call", "call-1")
	checkLookup(t, s, q, 400, "")
	q.Set("call", fmt.Sprintf("%x", sha256.Sum256([]byte("call-1"))))
	q.Set("generation", "2")
	checkLookup(t, s, q, 409, "")
	q.Set("generation", "1")
	q.Set("reader", "another")
	checkLookup(t, s, q, 409, "")
	q.Set("reader", session.ReaderID)
	for _, agent := range []string{"claude", "codex"} {
		s.Store.Apply(observe.Event{Agent: agent, SessionID: session.SessionID, Kind: "source.ready", Source: observe.Source{Path: session.Path + ".duplicate", Generation: 1}})
		if agent == "claude" {
			checkLookup(t, s, q, 200, "matched")
		} else {
			checkLookup(t, s, q, 409, "")
		}
	}
}

func TestInvestigationRewriteAndAppend(t *testing.T) {
	s, session, q := lookupFixture(t, "codex", lookupCodex, true)
	write := func(content string) {
		if err := os.WriteFile(session.Path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(lookupCodex, "SECRET_REQUEST", "SECRET_CHANGED", 1))
	checkLookup(t, s, q, 409, "")
	appended := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":"done"}}` + "\n"
	write(lookupCodex + appended)
	checkLookup(t, s, q, 409, "")
	n, err := observe.NewNormalizer("codex", true)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	source := observe.Source{Kind: "jsonl", Path: session.Path, ReaderID: session.ReaderID, Generation: 1, Offset: int64(len(lookupCodex)), EndOffset: int64(len(lookupCodex) + len(appended))}
	s.Store.ApplyBatch(n.Normalize(observe.Record{Source: source, Data: []byte(strings.TrimSuffix(appended, "\n"))}, time.Now()))
	checkLookup(t, s, q, 200, "matched")
	if err := os.Rename(session.Path, session.Path+".gone"); err != nil {
		t.Fatal(err)
	}
	checkLookup(t, s, q, 503, "")
}
func TestInvestigationBookkeeping(t *testing.T) {
	for _, tc := range []struct{ agent, call string }{{"codex", "exec-1"}, {"claude", "error-string"}} {
		t.Run(tc.agent, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "native-shapes", tc.agent+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			s, _, q := lookupFixture(t, tc.agent, string(data), false)
			q.Set("call", fmt.Sprintf("%x", sha256.Sum256([]byte(tc.call))))
			r := checkLookup(t, s, q, 200, "matched")
			if r.Result == nil || !r.Result.Error || r.Result.Content != "" {
				t.Fatal("failure status or privacy lost")
			}
		})
	}
	const mirrors = `{"type":"token_usage_record","payload":{"thread_id":"native-session","thread_token_usage":{"input_tokens":15,"output_tokens":9,"total_tokens":24}}}
{"type":"event_msg","payload":{"type":"item_started"}}
{"type":"event_msg","payload":{"type":"token_count"}}
{"type":"event_msg","payload":{"type":"item_completed"}}
{"type":"response_item","payload":{"type":"reasoning"}}
`
	s, _, q := lookupFixture(t, "codex", lookupMeta+lookupRequest+mirrors+lookupResult, false)
	checkLookup(t, s, q, 200, "matched")
}

func TestInvestigationBounds(t *testing.T) {
	s, item, q := lookupFixture(t, "codex", strings.Replace(lookupCodex, "SECRET_REQUEST", strings.Repeat("x", maxContentBytes+1), 1), true)
	r := checkLookup(t, s, q, 200, "matched")
	if r.Request == nil || len(r.Request.Content) != maxContentBytes || !r.Request.Clipped {
		t.Fatal("unbounded or unmarked request")
	}
	for range cap(s.historySlots) {
		s.historySlots <- struct{}{}
	}
	checkLookup(t, s, q, 429, "")
	for range cap(s.historySlots) {
		<-s.historySlots
	}
	if err := os.Truncate(item.Path, (64<<20)+1); err != nil {
		t.Fatal(err)
	}
	checkLookup(t, s, q, 200, "incomplete")
}
