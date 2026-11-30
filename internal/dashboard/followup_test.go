package dashboard

import (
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

func TestParentFollowupEvidenceAndBoundaries(t *testing.T) {
	answer := observe.Event{SessionID: "parent", Kind: "agent.message", ContentCaptured: true, Content: "answer", Communication: &observe.Communication{Author: "child", Recipient: "parent"}}
	for _, tc := range []struct {
		name string
		edit func(*observe.Event)
		want bool
	}{
		{"exact return", func(*observe.Event) {}, true},
		{"native final return wrapper", func(e *observe.Event) {
			e.Content = "Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\nanswer"
		}, true},
		{"wrapper sender mismatch", func(e *observe.Event) {
			e.Content = "Message Type: FINAL_ANSWER\nTask name: parent\nSender: sibling\nPayload:\nanswer"
		}, false},
		{"wrapper recipient mismatch", func(e *observe.Event) {
			e.Content = "Message Type: FINAL_ANSWER\nTask name: other\nSender: child\nPayload:\nanswer"
		}, false},
		{"unanchored wrapper", func(e *observe.Event) {
			e.Content = "quoted: Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\nanswer"
		}, false},
		{"unknown wrapper type", func(e *observe.Event) {
			e.Content = "Message Type: MESSAGE\nTask name: parent\nSender: child\nPayload:\nanswer"
		}, false},
		{"wrapper preserves whitespace", func(e *observe.Event) {
			e.Content = "Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\nanswer\n"
		}, false},
		{"nested wrapper", func(e *observe.Event) {
			e.Content = strings.Repeat("Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\n", 2) + "answer"
		}, false},
		{"partial wrapper", func(e *observe.Event) {
			e.Content = "Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\nanswer"
			e.PartialRecord = true
		}, false},
		{"task path", func(e *observe.Event) { e.Communication.Author = "/root/review" }, true},
		{"other child", func(e *observe.Event) { e.Communication.Author = "sibling" }, false},
		{"wrong recipient", func(e *observe.Event) { e.Communication.Recipient = "other" }, false},
		{"missing recipient", func(e *observe.Event) { e.Communication.Recipient = "" }, false},
		{"other source owner", func(e *observe.Event) { e.SessionID = "other" }, false},
		{"changed answer", func(e *observe.Event) { e.Content += " changed" }, false},
		{"ordinary prose", func(e *observe.Event) { e.Kind = "message.assistant" }, false},
		{"spawn result", func(e *observe.Event) { e.Kind = "tool.result" }, false},
		{"partial", func(e *observe.Event) { e.PartialRecord = true }, false},
		{"clipped", func(e *observe.Event) { e.ContentClipped = true }, false},
		{"hidden", func(e *observe.Event) { e.ContentCaptured = false }, false},
		{"inherited", func(e *observe.Event) { e.Inherited = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := parentFollowup{parentID: "parent", childID: "child", childPath: "/root/review", hash: answerHash(answer)}
			e := answer
			communication := *answer.Communication
			e.Communication = &communication
			tc.edit(&e)
			if got := f.match(e) == "child_return"; got != tc.want {
				t.Fatalf("match=%v, want=%v", got, tc.want)
			}
		})
	}
	for _, boundary := range []string{"agent.message", "message.user", "turn.started", "turn.ended", "context.compacted", "record.oversized", "record.unsupported"} {
		f := parentFollowup{parentID: "parent", childID: "child", hash: answerHash(answer)}
		f.match(answer)
		f.match(observe.Event{SessionID: "parent", Kind: boundary})
		if f.match(observe.Event{SessionID: "parent", Kind: "tool.requested"}) != "" {
			t.Fatalf("continued across %s", boundary)
		}
	}
	f := parentFollowup{parentID: "parent", childID: "child", hash: answerHash(answer)}
	for i := 0; i < 2; i++ { // Identical returns are all shown, never chosen by time.
		if f.match(answer) != "child_return" {
			t.Fatal("lost repeated return")
		}
		for _, kind := range []string{"tool.requested", "tool.result", "message.assistant"} {
			if f.match(observe.Event{SessionID: "parent", Kind: kind}) != "parent_continuation" {
				t.Fatal("lost tool-first continuation")
			}
		}
		if f.match(observe.Event{SessionID: "parent", Kind: "message.assistant"}) != "" {
			t.Fatal("unbounded continuation")
		}
	}
}

func TestParentFollowupCanonicalTaskPathWithoutRootPath(t *testing.T) {
	s := &Server{Store: NewStore(true), options: Options{IncludeContent: true}}
	parent := observe.Event{Agent: "codex", SessionID: "parent", Source: observe.Source{Path: "parent-source", Generation: 1}}
	child := observe.Event{Agent: "codex", SessionID: "child", Source: observe.Source{Path: "child-source", Generation: 1}, AgentContext: observe.AgentContext{ParentThreadID: "parent", AgentPath: "/root/review"}}
	s.Store.Apply(parent)
	s.Store.Apply(child)
	p, _, _ := s.Store.Session(sourceID("codex", "parent-source"))
	answer := "first line\nPayload:\nlast line"
	q := historyQuery{Child: sourceID("codex", "child-source"), Answer: answerHash(observe.Event{ContentCaptured: true, Content: answer})}
	f, err := s.newParentFollowup(p, q)
	if err != nil || f.parentPath != "/root" {
		t.Fatalf("missing scoped parent task path: %+v %v", f, err)
	}
	e := observe.Event{SessionID: "parent", Kind: "agent.message", ContentCaptured: true, Content: "Message Type: FINAL_ANSWER\nTask name: /root\nSender: /root/review\nPayload:\n" + answer, Communication: &observe.Communication{Author: "/root/review", Recipient: "/root"}}
	if f.match(e) != "child_return" {
		t.Fatal("native wrapped return not matched")
	}
	for _, taskPath := range []string{"relative/review", "/root/../review", "/root//review", "/"} {
		child.AgentContext.AgentPath = taskPath
		s.Store.Apply(child)
		f, err = s.newParentFollowup(p, q)
		if err != nil || f.parentPath != "" {
			t.Fatalf("derived a parent from noncanonical path %q: %+v %v", taskPath, f, err)
		}
	}
	child.AgentContext.AgentPath = "/root/review"
	s.Store.Apply(child)
	sibling := child
	sibling.SessionID, sibling.Source.Path = "sibling", "sibling-source"
	s.Store.Apply(sibling)
	f, err = s.newParentFollowup(p, q)
	if err != nil || f.childPath != "" || f.parentPath != "" || f.match(e) != "" {
		t.Fatalf("ambiguous task path produced a link: %+v %v", f, err)
	}
}

func TestAnswerFingerprintUsesFullContentAndRespectsPrivacy(t *testing.T) {
	e := observe.Event{Kind: "message.assistant", ContentCaptured: true, Content: strings.Repeat("long answer ", 1000)}
	var overview AgentOverview
	overview.apply(e)
	if overview.LatestReply.AnswerHash != answerHash(e) || !overview.LatestReply.Clipped {
		t.Fatal("preview lost full answer identity")
	}
	preview := e
	preview.Content = overview.LatestReply.Content
	if answerHash(preview) == answerHash(e) {
		t.Fatal("matched only the excerpt")
	}
	e.ContentCaptured = false
	if entry, _ := displayEvent(e); entry.AnswerHash != "" {
		t.Fatal("metadata-only answer fingerprint exposed")
	}
	s := NewStore(false)
	e = sample("child")
	e.Kind, e.Content = "message.assistant", "private answer"
	s.Apply(e)
	_, entries, _ := s.Session(sourceID("codex", "child"))
	for _, entry := range entries {
		if entry.AnswerHash != "" || entry.Content != "" {
			t.Fatal("store boundary leaked answer evidence")
		}
	}
}

func TestParentFollowupHistoryAcrossPagesAndValidation(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	path := filepath.Join(root, "rollout-parent.jsonl")
	var data strings.Builder
	data.WriteString(`{"type":"session_meta","payload":{"id":"parent"}}` + "\n")
	for i := 0; i < 4998; i++ {
		data.WriteString(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"unrelated"}}` + "\n")
	}
	data.WriteString(`{"type":"response_item","payload":{"type":"agent_message","author":"child","recipient":"parent","content":"answer"}}` + "\n")
	data.WriteString(`{"type":"response_item","payload":{"type":"function_call","call_id":"fix","name":"exec_command","arguments":"apply fix"}}` + "\n")
	data.WriteString(`{"type":"response_item","payload":{"type":"function_call_output","call_id":"fix","output":"done"}}` + "\n")
	data.WriteString(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":"parent follow-up"}}` + "\n")
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Options{Roots: []Root{{Agent: "codex", Path: root}}, IncludeContent: true, Poll: time.Second, MaxRecordBytes: 4096}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	parentEvent := observe.Event{Agent: "codex", SessionID: "parent", Source: observe.Source{Path: path, Generation: 1}}
	s.Store.Apply(parentEvent)
	childEvent := observe.Event{Agent: "codex", SessionID: "child", Source: observe.Source{Path: filepath.Join(root, "rollout-child.jsonl"), Generation: 1}, AgentContext: observe.AgentContext{ParentThreadID: "parent", AgentPath: "/root/review"}}
	s.Store.Apply(childEvent)
	childID := sourceID("codex", childEvent.Source.Path)
	hash := answerHash(observe.Event{ContentCaptured: true, Content: "answer"})
	query := url.Values{"id": {sourceID("codex", path)}, "child": {childID}, "answer": {hash}}
	get := func(params url.Values, status int) historyPage {
		t.Helper()
		r := httptest.NewRequest("GET", "http://"+s.authority+"/api/history?"+params.Encode(), nil)
		r.Header.Set("Authorization", "Bearer "+s.token)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var page historyPage
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	page := get(query, 200)
	entries, pages := append([]Entry{}, page.Events...), 1
	for page.Next != "" {
		page = get(url.Values{"id": query["id"], "cursor": {page.Next}}, 200)
		entries = append(entries, page.Events...)
		pages++
	}
	if pages < 2 || len(entries) != 4 || entries[0].FollowupRole != "child_return" || entries[1].Tool != "exec_command" || entries[3].Content != "parent follow-up" {
		t.Fatalf("page continuation lost: pages=%d entries=%+v", pages, entries)
	}
	for _, entry := range entries[1:] {
		if entry.FollowupRole != "parent_continuation" || entry.Source.Offset <= entries[0].Source.Offset || entry.Source.ReaderID != entries[0].Source.ReaderID {
			t.Fatal("lost parent source provenance")
		}
	}
	query.Set("answer", answerHash(observe.Event{ContentCaptured: true, Content: "missing"}))
	page = get(query, 200)
	for {
		if len(page.Events) != 0 {
			t.Fatal("invented a match")
		}
		if page.Next == "" {
			break
		}
		page = get(url.Values{"id": query["id"], "cursor": {page.Next}}, 200)
	}
	s.options.IncludeContent = false
	get(query, 400)
	s.options.IncludeContent = true
	for _, duplicate := range []observe.Event{parentEvent, childEvent} {
		duplicate.Source.Path += ".copy"
		s.Store.Apply(duplicate)
		get(query, 400)
	}
	if _, err := s.newParentFollowup(Session{Agent: "claude"}, historyQuery{Child: childID, Answer: hash}); err == nil {
		t.Fatal("unsupported return provider accepted")
	}
	if s.evidenceBudget.Used() != 0 {
		t.Fatal(fmt.Sprintf("finished scans retained %d bytes", s.evidenceBudget.Used()))
	}
}
