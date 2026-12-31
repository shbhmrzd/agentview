package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

type historyRead struct {
	failures      *failureRead
	mu            sync.Mutex
	retired       atomic.Bool
	id            string
	pager         *observe.HistoryPager
	query         historyQuery
	buffer        []observe.Event
	more, started bool
	scanned       int
	page          int
	last          historyPage
	owner         historyOwner
	codexContext  codexContext
	followup      *parentFollowup
	lastPromptEnd int64  // Multiple text blocks in one native user record form one outline item.
	parentAnchor  string // Most recent visible prompt before any uninterpreted record.
	parentSession string
	anchorFound   bool
	includeUsage  bool
	trace         bool
	finishedTrace bool      // guarded by Server.historyMu
	touched       time.Time // guarded by Server.historyMu
}
type historyQuery struct {
	Participant string `json:"participant,omitempty"`
	Anchor      string `json:"anchor,omitempty"`
	Child       string `json:"child,omitempty"`
	Answer      string `json:"answer,omitempty"`
	Text        string `json:"text,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Call        string `json:"call,omitempty"`
	AfterCall   string `json:"after_call,omitempty"`
}

// codexContext belongs to one frozen read. Advance before filtering, since a
// query for one tool can skip the session or turn metadata that describes it.
type codexContext struct {
	cwd, turn string
	inTurn    bool
}

func (c *codexContext) advance(e observe.Event) {
	switch {
	case e.Inherited:
		return
	case e.UninterpretedRecord(), e.PartialRecord, e.Kind == "turn.ended", e.Kind == "turn.interrupted":
		*c = codexContext{}
	case e.Kind == "session.metadata", e.Kind == "session.context":
		*c = codexContext{cwd: e.RecordCWD, turn: e.TurnID, inTurn: e.Kind == "session.context"}
	case c.turn != "" && e.TurnID != "" && e.TurnID != c.turn:
		*c = codexContext{}
	case e.Kind == "turn.started" && c.inTurn && (c.turn == "" || e.TurnID == ""):
		// Without matching IDs a second start cannot reuse an earlier turn.
		*c = codexContext{}
	case e.Kind == "turn.started" || e.TurnID != "":
		c.turn, c.inTurn = e.TurnID, true
	}
}

// entry advances the query in source order, including over non-displayable
// records which can invalidate a follow-up. A jump keeps the decoder and tool
// correlations accumulated on its way to the selected occurrence.
func (h *historyRead) entry(e observe.Event) (Entry, bool) {
	if h.failures != nil {
		h.failures.records.add(&e)
	}
	if e.Agent == "codex" {
		h.codexContext.advance(e)
	}
	if h.includeUsage && e.Kind == "usage.snapshot" && e.Usage != nil && !e.Inherited && !e.PartialRecord {
		// Project counters and provenance only. A Claude report can originate
		// in the same native row as private content or a tool request.
		return Entry{
			ID: e.ID, Kind: e.Kind, NativeType: e.NativeType, Source: e.Source,
			Time: e.OccurredAt, TimeStatus: e.TimeStatus, ObservedAt: e.ObservedAt,
			Usage: e.Usage, UsageBasis: e.UsageBasis, ContextWindow: e.AgentContext.ContextWindow,
		}, true
	}
	var prompt, failure string
	if h.query.outline() || h.query.Anchor != "" && !h.anchorFound {
		item, ok := h.outlineEntry(e)
		if !ok {
			return Entry{}, false
		}
		if h.query.outline() {
			return item, true
		}
		if h.query.Anchor != item.PromptAnchor && h.query.Anchor != item.FailureAnchor {
			return Entry{}, false
		}
		h.anchorFound = true
		prompt, failure = item.PromptAnchor, item.FailureAnchor
	}
	role := ""
	if h.followup != nil {
		role = h.followup.match(e)
		if role == "" {
			return Entry{}, false
		}
	} else if !h.query.matches(e) {
		return Entry{}, false
	}
	entry, ok := displayEvent(e)
	if !ok {
		return Entry{}, false
	}
	entry.PromptAnchor, entry.FailureAnchor, entry.FollowupRole = prompt, failure, role
	entry.Content, entry.Clipped = e.Content, e.ContentClipped
	if h.failures != nil {
		entry.FailureRef = h.failures.reference(e)
		if e.Kind == "tool.requested" && !e.Inherited && !e.PartialRecord {
			entry.InputGroup = e.InputGroup
		}
	}
	if e.ContentCaptured && !e.PartialRecord && !e.Inherited && (e.Kind == "tool.requested" || e.Kind == "tool.result") {
		entry.TestEvidence = verify.RecordedTestEvidence(&e)
		switch e.Agent {
		case "codex":
			entry.ContextCWD = h.codexContext.cwd
		case "claude":
			entry.ContextCWD = e.RecordCWD
			// Match only the answer validated by the native decoder. The full
			// tool result can also contain IDs, usage and routing metadata.
			if e.Kind == "tool.result" && (e.ToolName == "Agent" || e.ToolName == "Task") &&
				entry.ReturnState == "completed" && entry.CorrelationStatus == "paired" &&
				len(e.RelatedAgentIDs) == 1 && !e.Failed() {
				answer := e
				answer.Content = e.AgentReturn.Content
				entry.ReturnHash = answerHash(answer)
			}
		}
	}
	return entry, true
}

func (q historyQuery) active() bool {
	return q.Participant != "" || q.Child != "" || q.Answer != "" || q.Text != "" || q.Kind != "" && q.Kind != "all" || q.Call != "" || q.AfterCall != ""
}
func (q historyQuery) matches(e observe.Event) bool {
	if q.Participant != "" && q.Participant != copilotParticipant(e) {
		return false
	}
	if e.Agent == "copilot" && (q.Call != "" || q.AfterCall != "") {
		if q.Participant == "" || q.Participant == "unknown" || e.CheckpointReplay != nil && *e.CheckpointReplay {
			return false
		}
		if q.Call != "" && (e.Call == nil || e.Call.Status != "pending" && e.Call.Status != "paired") {
			return false
		}
	}
	if q.Answer != "" && (e.Kind != "message.assistant" || answerHash(e) != q.Answer) {
		return false
	}
	if q.Call != "" && e.ToolCallID != q.Call {
		return false
	}
	if q.AfterCall != "" {
		found := false
		for _, id := range e.PrecedingCalls {
			if id == q.AfterCall {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	switch q.Kind {
	case "", "all":
	case "recorded-failures":
		if !recordedFailure(e) {
			return false
		}
	case "failures":
		if !e.Failed() {
			return false
		}
	case "coordination":
		if e.Coordination == nil && e.Communication == nil && !strings.HasPrefix(e.Kind, "subagent.") {
			return false
		}
	default:
		if !strings.HasPrefix(e.Kind, q.Kind) {
			return false
		}
	}
	if q.Text == "" {
		return true
	}
	texts := []string{e.Content, e.ToolName, e.ToolCallID, e.Detail}
	if e.Coordination != nil {
		texts = append(texts, e.Coordination.Target)
	}
	if e.Communication != nil {
		texts = append(texts, e.Communication.Author, e.Communication.Recipient)
	}
	for _, text := range texts {
		if strings.Contains(strings.ToLower(text), q.Text) {
			return true
		}
	}
	return false
}

type historyPage struct {
	OwnerConflict    bool                      `json:"owner_conflict,omitempty"`
	SnapshotCoverage *observe.SnapshotCoverage `json:"snapshot_coverage,omitempty"`
	Previous         string                    `json:"previous_cursor,omitempty"`
	Events           []Entry                   `json:"events"`
	Diagnostics      map[string]int            `json:"diagnostic_counts"`
	ReadAt           string                    `json:"read_at"`
	Next             string                    `json:"next_cursor,omitempty"`
	Page             int                       `json:"page"`
	Source           observe.Source            `json:"source"`
	Coverage         string                    `json:"coverage"`
	Query            historyQuery              `json:"query"`
	Searching        bool                      `json:"searching"`
	Scanned          int                       `json:"scanned"`
}

type apiError struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Recovery string `json:"recovery"`
}

func writeAPIError(w http.ResponseWriter, status int, code, message, recovery string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, struct {
		Error apiError `json:"error"`
	}{apiError{code, message, recovery}})
}
func closeHistory(h *historyRead) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pager.Close()
	h.buffer = nil
	h.last = historyPage{}
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, session Session) {
	select {
	case s.historySlots <- struct{}{}:
		defer func() { <-s.historySlots }()
	default:
		writeAPIError(w, 429, "reader_busy", "History reader busy; retry shortly.", "retry")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	includeUsage := r.URL.Query().Has("usage")
	if session.CaptureMode == "snapshot_observation" {
		if includeUsage {
			writeAPIError(w, 400, "invalid_query", "Usage history requires a supported transcript.", "refresh")
			return
		}
		if r.URL.Query().Has("consequences") {
			writeAPIError(w, 400, "invalid_query", "Failure tracing requires a supported transcript.", "refresh")
			return
		}
		s.snapshotHistory(ctx, w, r, session)
		return
	}
	key, pageText, _ := strings.Cut(r.URL.Query().Get("cursor"), ".")
	page := 1
	if key != "" {
		n, err := strconv.Atoi(pageText)
		if err != nil || n < 1 {
			writeAPIError(w, 400, "invalid_cursor", "Invalid history cursor.", "refresh")
			return
		}
		page = n
	}
	query := historyQuery{Participant: r.URL.Query().Get("participant"), Anchor: r.URL.Query().Get("anchor"), Child: r.URL.Query().Get("child"), Answer: r.URL.Query().Get("answer"), Text: strings.ToLower(strings.TrimSpace(r.URL.Query().Get("query"))), Kind: r.URL.Query().Get("kind"), Call: r.URL.Query().Get("call"), AfterCall: r.URL.Query().Get("after_call")}
	trace := r.URL.Query().Has("consequences")
	supported := session.Agent == "codex" || session.Agent == "claude"
	if includeUsage && (!supported || trace || len(r.URL.Query()["usage"]) != 1 || r.URL.Query().Get("usage") != "1" ||
		r.URL.Query().Has("cursor") || query != (historyQuery{})) {
		writeAPIError(w, 400, "invalid_query", "Request usage on a new unfiltered Claude Code or Codex transcript read.", "refresh")
		return
	}
	if trace && (!supported || len(r.URL.Query()["consequences"]) != 1 || r.URL.Query().Get("consequences") != "1" ||
		r.URL.Query().Has("cursor") || query != (historyQuery{})) {
		writeAPIError(w, 400, "invalid_query", "Start a failure trace on an unfiltered Claude Code or Codex transcript.", "refresh")
		return
	}
	if len(r.URL.Query()["participant"]) > 1 || !validParticipantQuery(session.Agent, query) {
		writeAPIError(w, 400, "invalid_participant", "Select one recorded Copilot participant for call or reply navigation.", "refresh")
		return
	}
	if len(query.Participant)+len(query.Anchor)+len(query.Child)+len(query.Answer)+len(query.Text)+len(query.Kind)+len(query.Call)+len(query.AfterCall) > 8192 {
		writeAPIError(w, 400, "invalid_query", "Search parameters exceed the supported limit.", "refresh")
		return
	}
	if query.Anchor != "" || query.outline() {
		if !s.options.IncludeContent {
			writeAPIError(w, 400, "outline_unavailable", "The conversation outline requires content-enabled history.", "refresh")
			return
		}
		filter := query
		filter.Anchor = ""
		if query.outline() && query.Anchor == "" {
			filter.Kind = ""
		}
		digest, err := hex.DecodeString(query.Anchor)
		if filter.active() || query.Anchor != "" && (err != nil || len(digest) != sha256.Size) {
			writeAPIError(w, 400, "invalid_query", "Use a single conversation outline or jump query.", "refresh")
			return
		}
	}
	var followup *parentFollowup
	if key == "" && query.Child != "" {
		var err error
		followup, err = s.newParentFollowup(session, query)
		if err != nil {
			writeAPIError(w, 400, "followup_unavailable", err.Error(), "refresh")
			return
		}
	}
	switch query.Kind {
	case "", "all", "message.", "tool.", "turn.", "context.", "coordination", "failures", "recorded-failures", "tool.requested", "tool.result", "prompts", "outline":
	default:
		writeAPIError(w, 400, "invalid_filter", "Unknown history filter.", "refresh")
		return
	}
	// Never close a pager while another request is using it. Mark it retired
	// under the registry lock; release its budget after taking its own lock.
	retired := []*historyRead{}
	defer func() {
		for _, h := range retired {
			closeHistory(h)
		}
	}()
	s.historyMu.Lock()
	if s.histories == nil {
		s.histories = map[string]*historyRead{}
	}
	for k, h := range s.histories {
		if time.Since(h.touched) > 10*time.Minute {
			delete(s.histories, k)
			h.retired.Store(true)
			retired = append(retired, h)
		}
	}
	h := s.histories[key]
	if key == "" {
		if len(s.histories) >= 8 {
			// A tree can read more sources than there are cursor slots.
			// Prefer completed traces, retaining last-page retries until
			// there is pressure. Keep LRU ordering within each class.
			var oldest string
			var old *historyRead
			for k, v := range s.histories {
				if old == nil || (v.finishedTrace && !old.finishedTrace) ||
					(v.finishedTrace == old.finishedTrace && v.touched.Before(old.touched)) {
					oldest, old = k, v
				}
			}
			delete(s.histories, oldest)
			old.retired.Store(true)
			retired = append(retired, old)
		}
		root := ""
		for _, candidate := range s.options.Roots {
			if candidate.Agent == session.Agent {
				root = candidate.Path
				break
			}
		}
		options := observe.NormalizerOptions{IncludeContent: s.options.IncludeContent, EvidenceBudget: s.evidenceBudget}
		if trace {
			options.GroupToolInput = privateInputGroups()
		}
		if query.outline() || query.Anchor != "" {
			options.OutlineAnchorScope = fmt.Sprintf("%s/%d", session.ReaderID, session.Generation)
		}
		pager, err := observe.NewHistoryPager(root, session.Path, session.Agent, options, s.options.MaxRecordBytes)
		if err != nil {
			s.historyMu.Unlock()
			writeAPIError(w, 503, "source_unavailable", "History source could not be opened. Restore it and refresh history.", "refresh")
			return
		}
		key = rand.Text()
		h = &historyRead{id: session.ID, trace: trace, includeUsage: includeUsage, pager: pager, query: query, followup: followup, owner: expectedOwner(session, query)}
		// Give ordinary history and both failure searches a direct link to
		// the same investigation. Only the explicit trace groups tool inputs.
		if supported && ((!query.active() && query.Anchor == "") || query.Kind == "recorded-failures" || query.Kind == "failures") {
			h.failures = &failureRead{key: s.failureKey, source: session.ID, reader: session.ReaderID, generation: session.Generation}
		}
		s.histories[key] = h
	}
	if h == nil || h.id != session.ID {
		s.historyMu.Unlock()
		writeAPIError(w, 409, "cursor_expired", "History cursor expired.", "refresh")
		return
	}
	h.touched = time.Now()
	s.historyMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.retired.Load() {
		writeAPIError(w, 409, "cursor_expired", "History cursor expired.", "refresh")
		return
	}
	if h.owner != expectedOwner(session, h.query) {
		h.last.OwnerConflict = true
	}
	if page == h.page {
		h.last.write(w)
		return
	}
	if page != h.page+1 {
		writeAPIError(w, 409, "cursor_order", "History pages must be read in order.", "refresh")
		return
	}
	result := historyPage{Events: []Entry{}, Diagnostics: map[string]int{}, ReadAt: h.pager.ReadAt().UTC().Format(time.RFC3339Nano), Page: page, Query: h.query, Coverage: "Frozen first-open boundary; append-only consistency checks, not an atomic filesystem snapshot. Missing/oversized/unsupported records remain diagnostics. Search preserves source order and never treats a following reply as acknowledgement."}
	result.OwnerConflict = h.last.OwnerConflict
	limit := 200
	if h.query.active() || h.query.Anchor != "" && !h.anchorFound {
		limit = 5000
	}
	bytes, processed := 0, 0
	started := time.Now()
	for processed < limit && len(result.Events) < 200 && bytes < 2*1024*1024 && (processed == 0 || time.Since(started) < 750*time.Millisecond) {
		if len(h.buffer) == 0 {
			if h.started && !h.more {
				break
			}
			events, more, err := h.pager.Next(ctx, 200)
			if err != nil {
				s.historyMu.Lock()
				if s.histories[key] == h {
					delete(s.histories, key)
				}
				s.historyMu.Unlock()
				h.retired.Store(true)
				h.pager.Close()
				h.buffer = nil
				writeAPIError(w, 409, "history_invalidated", "History changed or became unreadable.", "refresh")
				return
			}
			h.buffer, h.more, h.started = events, more, true
			if len(h.buffer) == 0 {
				break
			}
		}
		e := h.buffer[0]
		h.buffer[0] = observe.Event{}
		h.buffer = h.buffer[1:]
		processed++
		h.scanned++
		entry, ok := h.entry(e)
		result.OwnerConflict = result.OwnerConflict || h.owner.conflict(e, ok)
		if ok {
			result.Events = append(result.Events, entry)
			bytes += len(entry.Content)
		} else if e.UninterpretedRecord() {
			result.Diagnostics[e.Kind+":"+e.NativeType]++
		}
	}
	result.Source = h.pager.Source()
	result.Scanned = h.scanned
	waitingForAnchor := h.query.Anchor != "" && !h.anchorFound
	result.Searching = h.query.active() || waitingForAnchor
	if h.more || len(h.buffer) > 0 {
		result.Next = fmt.Sprintf("%s.%d", key, page+1)
	} else {
		h.pager.Close()
		if waitingForAnchor {
			h.retired.Store(true)
			writeAPIError(w, 409, "prompt_unavailable", "This entry is no longer at its recorded position. Reopen the outline to refresh it.", "refresh")
			return
		}
	}
	h.page, h.last = page, result
	if h.trace && result.Next == "" {
		s.historyMu.Lock()
		h.finishedTrace = true
		s.historyMu.Unlock()
	}
	result.write(w)
}
