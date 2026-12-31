// Package dashboard provides an ephemeral, read-only browser view of local
// session sources. Source activity is never interpreted as process liveness.
package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

const (
	maxLiveEvents    = 2000
	maxSessionEvents = 120
	maxContentBytes  = 8192
)

type Entry struct {
	TestEvidence *verify.TestEvidence `json:"test_evidence,omitempty"` // Opt-in frozen history only.

	// Only present on opt-in history reads for context investigations.
	Usage         *observe.TokenUsage `json:"usage,omitempty"`
	UsageBasis    string              `json:"usage_basis,omitempty"`
	ContextWindow *int64              `json:"context_window,omitempty"`

	FailureRef         string `json:"failure_ref,omitempty"`
	InputGroup         string `json:"input_group,omitempty"`
	Inherited          bool   `json:"inherited,omitempty"`
	ReturnState        string `json:"return_state,omitempty"`
	Participant        string `json:"participant,omitempty"`
	NativeAgentID      string `json:"native_agent_id,omitempty"`
	CheckpointReplay   bool   `json:"checkpoint_replay,omitempty"`
	FailureAnchor      string `json:"failure_anchor,omitempty"`
	ParentPromptAnchor string `json:"parent_prompt_anchor,omitempty"`
	Workdir            string `json:"workdir,omitempty"`
	ContextCWD         string `json:"context_cwd,omitempty"` // History only. A recorded hint, not the tool's effective workdir.

	PromptAnchor      string                 `json:"prompt_anchor,omitempty"`
	AnswerHash        string                 `json:"answer_hash,omitempty"`
	ReturnHash        string                 `json:"return_hash,omitempty"` // Frozen Claude tool results only.
	FollowupRole      string                 `json:"followup_role,omitempty"`
	CorrelationStatus string                 `json:"correlation_status,omitempty"`
	RelatedAgentPaths []string               `json:"related_agent_paths,omitempty"`
	PartialRecord     bool                   `json:"partial_record,omitempty"`
	Outcome           *observe.Outcome       `json:"outcome,omitempty"`
	Communication     *observe.Communication `json:"communication,omitempty"`
	RelatedAgentIDs   []string               `json:"related_agent_ids,omitempty"`
	Detail            string                 `json:"detail,omitempty"`
	Request           *Entry                 `json:"request,omitempty"`
	PrecedingCalls    []string               `json:"preceding_calls,omitempty"`
	Gap               string                 `json:"gap,omitempty"`
	ID                string                 `json:"id"`
	NativeID          string                 `json:"native_id,omitempty"`
	TurnID            string                 `json:"turn_id,omitempty"`
	TimeStatus        string                 `json:"time_status"`
	ObservedAt        string                 `json:"observed_at"`
	Coordination      *observe.Coordination  `json:"coordination,omitempty"`
	DurationMS        *int64                 `json:"duration_ms,omitempty"`
	Source            observe.Source         `json:"source"`
	NativeType        string                 `json:"native_type"`
	Sequence          uint64                 `json:"sequence"`
	Kind              string                 `json:"kind"`
	Time              string                 `json:"time"`
	Tool              string                 `json:"tool,omitempty"`
	CallID            string                 `json:"call_id,omitempty"`
	Content           string                 `json:"content,omitempty"`
	Captured          bool                   `json:"captured"`
	Clipped           bool                   `json:"clipped,omitempty"`
	Phase             string                 `json:"phase,omitempty"`
	Error             bool                   `json:"error,omitempty"`
}

type Session struct {
	RevealRef           string        `json:"reveal_ref,omitempty"`
	WorkspaceKey        string        `json:"workspace_key,omitempty"`
	MenuTarget          string        `json:"menu_target,omitempty"`
	Participants        []Participant `json:"participants,omitempty"`
	ParticipantsLimited bool          `json:"participants_limited,omitempty"`

	records            recordFingerprint
	recordEnd          int64 // end of the last JSONL record in the fingerprint
	inboxID            string
	inboxUpdate        bool
	inboxReady         bool
	CaptureMode        string                    `json:"capture_mode,omitempty"`
	SnapshotRevision   string                    `json:"snapshot_revision,omitempty"`
	SnapshotUpdatedAt  string                    `json:"snapshot_updated_at,omitempty"`
	SnapshotCoverage   *observe.SnapshotCoverage `json:"snapshot_coverage,omitempty"`
	Metadata           *observe.SourceMetadata   `json:"source_metadata,omitempty"`
	SourceDetail       string                    `json:"source_detail,omitempty"`
	SnapshotCount      int                       `json:"snapshot_count,omitempty"`
	SnapshotEvicted    int                       `json:"snapshot_evicted,omitempty"`
	snapshotProblem    bool
	DelegationsOmitted uint64               `json:"delegations_omitted,omitempty"`
	Delegations        []Delegation         `json:"delegations,omitempty"`
	ReaderID           string               `json:"reader_id,omitempty"`
	Overview           *AgentOverview       `json:"overview,omitempty"`
	GroupID            string               `json:"group_id,omitempty"`
	Context            observe.AgentContext `json:"context"`
	Metrics            Metrics              `json:"metrics"`
	ParentEvidence     string               `json:"parent_evidence,omitempty"`
	ID                 string               `json:"id"`
	Agent              string               `json:"agent"`
	SessionID          string               `json:"session_id"`
	Title              string               `json:"title,omitempty"`
	TitleSource        string               `json:"title_source,omitempty"` // custom, ai or request
	Project            string               `json:"project"`
	Directory          string               `json:"directory"`
	Path               string               `json:"path"`
	Status             string               `json:"status"`
	LastActivity       string               `json:"last_activity"`
	LastUpdateAt       string               `json:"last_update_at,omitempty"`
	LiveCount          uint64               `json:"live_count"`
	Diagnostics        uint64               `json:"diagnostics"`
	Generation         int64                `json:"generation"`
	events             []Entry
	overview           AgentOverview
}

type Root struct {
	WaitForCreation bool   `json:"-"` // Implicit locations can be created after launch.
	Coverage        string `json:"coverage,omitempty"`
	Agent           string `json:"agent"`
	Path            string `json:"path"`
	Status          string `json:"status"`
	Detail          string `json:"detail,omitempty"`
}

type Snapshot struct {
	MultiProvider  bool              `json:"multi_provider,omitempty"`
	Sessions       []Session         `json:"sessions"`
	Roots          []Root            `json:"roots"`
	Diagnostics    map[string]uint64 `json:"diagnostics"`
	IncludeContent bool              `json:"include_content"`
	StartedAt      string            `json:"started_at"`
}

type Store struct {
	delegationOrder []struct{ id, resultID string }
	mu              sync.RWMutex
	sessions        map[string]*Session
	roots           map[string]Root
	diagnostics     map[string]uint64
	order           []struct {
		id  string
		seq uint64
	}
	sequence uint64
	content  bool
	started  string
}

func NewStore(content bool) *Store {
	return &Store{sessions: make(map[string]*Session), roots: make(map[string]Root), diagnostics: make(map[string]uint64), content: content, started: time.Now().UTC().Format(time.RFC3339Nano)}
}

func sourceID(agent, path string) string {
	h := sha256.Sum256([]byte(agent + "\x00" + path))
	return hex.EncodeToString(h[:16])
}

func (s *Store) SetRoot(root Root) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roots[sourceID(root.Agent, root.Path)] = root
}

func displayEvent(e observe.Event) (Entry, bool) {
	if !copilotMarker(e) && !strings.HasPrefix(e.Kind, "message.") && !strings.HasPrefix(e.Kind, "tool.") && !strings.HasPrefix(e.Kind, "turn.") && !strings.HasPrefix(e.Kind, "agent.") && e.Kind != "context.compacted" && e.Kind != "hook.summary" && e.Kind != "api.error" {
		return Entry{}, false
	}
	content := e.Content
	clipped := len(content) > maxContentBytes || e.ContentClipped
	if len(content) > maxContentBytes {
		content = content[:maxContentBytes]
		for !utf8.ValidString(content) {
			content = content[:len(content)-1]
		}
	}
	entry := Entry{RelatedAgentPaths: e.RelatedAgentPaths, PartialRecord: e.PartialRecord, Outcome: e.Outcome, Communication: e.Communication, RelatedAgentIDs: e.RelatedAgentIDs, Detail: e.Detail, ID: e.ID, NativeID: e.NativeID, TurnID: e.TurnID, TimeStatus: e.TimeStatus, ObservedAt: e.ObservedAt, Kind: e.Kind, Time: e.OccurredAt, Tool: e.ToolName, CallID: e.ToolCallID, Content: strings.Clone(content), Captured: e.ContentCaptured, Clipped: clipped, Phase: e.ObservationPhase, Error: e.Failed(), Source: e.Source, NativeType: e.NativeType, Coordination: e.Coordination, PrecedingCalls: e.PrecedingCalls, Gap: e.EvidenceGap}
	if e.Agent == "copilot" {
		entry.Participant = copilotParticipant(e)
		entry.NativeAgentID = e.NativeAgentID
		entry.CheckpointReplay = e.CheckpointReplay != nil && *e.CheckpointReplay
	}
	entry.Inherited = e.Inherited
	if e.ContentCaptured && e.AgentReturn != nil && (e.AgentReturn.Status == "async_launched" || e.AgentReturn.Status == "completed") {
		entry.ReturnState = e.AgentReturn.Status
	}
	if e.Kind == "message.assistant" {
		entry.AnswerHash = answerHash(e)
	}
	if e.Call != nil {
		entry.CorrelationStatus = e.Call.Status
		entry.Gap = strings.TrimSpace(entry.Gap + " " + e.Call.Detail)
		entry.DurationMS = e.Call.DurationMS
		if e.Call.Request != nil {
			request, _ := displayEvent(*e.Call.Request)
			if e.Agent == "copilot" {
				request.Participant, request.NativeAgentID = entry.Participant, e.Call.Request.NativeAgentID
			}
			entry.Request = &request
		}
	}
	return entry, true
}

func (s *Store) Apply(e observe.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply(e)
}

// ApplyBatch commits a replacement snapshot while holding the same lock for
// its boundary and contents, so readers never observe half a projection.
func (s *Store) ApplyBatch(events []observe.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range events {
		s.apply(event)
	}
}

func (s *Store) apply(e observe.Event) {
	if strings.HasPrefix(e.Kind, "directory.") {
		key := sourceID(e.Agent, e.Source.Path)
		if e.Kind == "directory.copilot_coverage" {
			root := s.roots[key]
			root.Agent, root.Path, root.Coverage = e.Agent, e.Source.Path, e.Detail
			s.roots[key] = root
			return
		}
		if e.Kind == "directory.ready" && s.roots[key].Status == "degraded" {
			return // Only an explicit successful rescan establishes recovery.
		}
		status := "watching"
		if e.Kind != "directory.ready" && e.Kind != "directory.recovered" {
			status = "degraded"
			s.diagnostics[e.Kind]++
		}
		s.roots[key] = Root{Agent: e.Agent, Path: e.Source.Path, Status: status, Detail: e.Detail, Coverage: s.roots[key].Coverage}
		return
	}
	if e.Source.Path == "" {
		return
	}
	id := sourceID(e.Agent, e.Source.Path)
	item := s.sessions[id]
	if item == nil {
		// Directory discovery is already bounded; keep a defensive UI bound too.
		if len(s.sessions) >= 20000 {
			s.diagnostics["dashboard.session_limit"]++
			return
		}
		item = &Session{ID: id, Agent: e.Agent, Path: e.Source.Path, Project: filepath.Base(filepath.Dir(e.Source.Path)), Status: "indexing", Generation: e.Source.Generation}
		s.sessions[id] = item
	}
	if e.Source.ReaderID != item.ReaderID || e.Source.Generation != item.Generation {
		item.records = recordFingerprint{}
		item.recordEnd = 0
		item.inboxID, item.inboxUpdate, item.inboxReady = "", false, false
	}
	// source.available restores access, not necessarily a complete replay.
	if e.Kind == "source.ready" {
		item.inboxReady = true
	}
	item.records.add(&e)
	if e.RecordDigest != [sha256.Size]byte{} {
		item.recordEnd = e.Source.EndOffset
	}
	item.CaptureMode = e.CaptureMode
	if e.Kind == "snapshot.updated" {
		item.events = nil
		item.Metrics = Metrics{}
		item.overview = AgentOverview{}
		item.LiveCount, item.SnapshotCount, item.SnapshotEvicted = 0, 0, 0
		item.LastUpdateAt = ""
		item.SnapshotRevision = e.Source.Revision
		item.SnapshotCoverage = e.SnapshotCoverage
		item.snapshotProblem = false
		item.Status, item.SourceDetail = "watching", ""
		if e.ObservationPhase == "snapshot_update" {
			item.SnapshotUpdatedAt = e.ObservedAt
		}
	}
	if e.Source.Generation > item.Generation {
		item.Generation = e.Source.Generation
		item.SessionID, item.Directory = "", ""
		item.Context = observe.AgentContext{}
		item.Participants, item.ParticipantsLimited = nil, false
		item.Title, item.TitleSource = "", ""
		item.GroupID, item.ParentEvidence = "", ""
		item.Project = filepath.Base(filepath.Dir(e.Source.Path))
		item.events = nil
		item.Metrics = Metrics{}
		item.Delegations = nil
		item.DelegationsOmitted = 0
		item.overview = AgentOverview{}
		item.LastUpdateAt = ""
	}
	if e.Metadata != nil {
		metadata := *e.Metadata
		if !s.content {
			metadata.Title = ""
		}
		item.Metadata = &metadata
		if metadata.Status == "available" && s.content {
			if title := requestTitle(metadata.Title); title != "" {
				item.Title, item.TitleSource = title, "metadata"
			} else if item.TitleSource == "metadata" {
				item.Title, item.TitleSource = "", ""
			}
		}
	}
	if e.SessionID != "" {
		item.SessionID = e.SessionID
	}
	item.ReaderID = e.Source.ReaderID
	if e.GroupSessionID != "" {
		item.GroupID = e.GroupSessionID
	}
	replay := e.Agent == "copilot" && e.CheckpointReplay != nil && *e.CheckpointReplay
	if e.Agent != "copilot" || e.Kind == "session.metadata" || e.Kind == "session.context" {
		item.Context = e.AgentContext
		if e.Agent == "copilot" && e.WorkingDirectory == "" {
			item.Directory = ""
			item.Project = filepath.Base(filepath.Dir(e.Source.Path))
		}
	}
	if item.Context.ParentThreadID != "" {
		item.ParentEvidence = "native parent_thread_id"
	}
	// Claude stores subagent transcripts beneath the owning session directory.
	// Keep this layout-derived edge distinct from a native parent identifier.
	if e.Agent == "claude" && filepath.Base(filepath.Dir(e.Source.Path)) == "subagents" {
		item.Context.ParentThreadID = filepath.Base(filepath.Dir(filepath.Dir(e.Source.Path)))
		item.ParentEvidence = "Claude transcript directory layout"
	}
	var duration *int64
	if !replay {
		previousFailures := item.Metrics.FailureEvidence
		duration = item.Metrics.apply(e)
		if item.Metrics.FailureEvidence != previousFailures {
			item.rememberFailure(e)
		}
	}
	if item.SnapshotCoverage != nil && (item.SnapshotCoverage.OmittedBefore > 0 || item.SnapshotCoverage.OmittedAfter > 0) {
		item.Metrics.Partial = true
	}
	if s.content && !replay && (e.Agent != "copilot" || e.NativeAgentID == "") {
		item.overview.apply(e)
		// Precedence: the user's custom title, then the agent-generated title,
		// then an excerpt of the first recorded user request.
		if title := requestTitle(e.SessionTitle); title != "" && (e.TitleSource != "ai" || item.TitleSource != "custom") {
			item.Title = title
			item.TitleSource = "custom"
			if e.TitleSource == "ai" {
				item.TitleSource = "ai"
			}
		}
		if item.Title == "" && e.Kind == "message.user" && e.ContentCaptured && !e.Inherited {
			if item.Title = requestTitle(e.Content); item.Title != "" {
				item.TitleSource = "request"
				if e.CaptureMode == "snapshot_observation" {
					item.TitleSource = "window_request"
				}
			}
		}
	}
	if e.WorkingDirectory != "" {
		item.Directory = e.WorkingDirectory
		item.Project = filepath.Base(e.WorkingDirectory)
	}
	when := e.SourceModifiedAt
	if e.ObservationPhase == "update" || e.ObservationPhase == "discovered_history" || e.ObservationPhase == "replacement_history" || e.ObservationPhase == "snapshot_update" && e.Kind == "snapshot.updated" {
		when = e.ObservedAt
	}
	if parsed, err := time.Parse(time.RFC3339Nano, when); err == nil {
		old, _ := time.Parse(time.RFC3339Nano, item.LastActivity)
		if parsed.After(old) {
			item.LastActivity = when
		}
	}
	switch e.Kind {
	case "source.ready", "source.available":
		if !item.snapshotProblem {
			item.Status, item.SourceDetail = "watching", ""
		} else {
			item.Status = "degraded"
		}
	case "source.unavailable":
		item.Status = "unavailable"
		item.SourceDetail = e.Detail
	case "snapshot.invalid", "snapshot.unsupported", "snapshot.oversized", "snapshot.unstable":
		item.Status, item.SourceDetail, item.snapshotProblem = "degraded", e.Detail, true
	case "snapshot.recovered":
		item.Status, item.SourceDetail, item.snapshotProblem = "watching", "", false
	}
	if e.Kind == "record.ignored" {
		return
	}
	if strings.HasPrefix(e.Kind, "record.") || item.Status == "degraded" && strings.HasPrefix(e.Kind, "snapshot.") || e.Kind == "source.unavailable" || e.Kind == "source.replaced" || e.Kind == "source.truncated" || e.Kind == "source.rewritten" {
		key := e.Kind
		if e.Kind == "record.unsupported" {
			key += ":" + e.NativeType
		}
		if _, ok := s.diagnostics[key]; !ok && len(s.diagnostics) >= 32 {
			// Keep overflow in its category so expected unrecognized types
			// never inflate the problem count.
			key = "other"
			if e.Kind == "record.unsupported" {
				key = "record.unsupported:other"
			}
		}
		s.diagnostics[key]++
		item.Diagnostics++
	}
	entry, ok := displayEvent(e)
	if !ok {
		return
	}
	if entry.Participant != "" {
		item.recordParticipant(entry)
	}
	if (len(entry.RelatedAgentIDs) > 0 || len(entry.RelatedAgentPaths) > 0) && entry.Kind == "tool.result" {
		item.Delegations = append(item.Delegations, Delegation{Result: entry})
		if len(item.Delegations) > 100 {
			item.Delegations = append([]Delegation(nil), item.Delegations[1:]...)
			item.DelegationsOmitted++
		}
		s.delegationOrder = append(s.delegationOrder, struct{ id, resultID string }{item.ID, entry.ID})
		if len(s.delegationOrder) > 1024 {
			old := s.delegationOrder[0]
			s.delegationOrder = s.delegationOrder[1:]
			if source := s.sessions[old.id]; source != nil && len(source.Delegations) > 0 && source.Delegations[0].Result.ID == old.resultID {
				source.Delegations[0] = Delegation{}
				source.Delegations = source.Delegations[1:]
				source.DelegationsOmitted++
			}
		}
	}
	if e.ObservationPhase == "history" && e.CaptureMode != "snapshot_observation" {
		return
	}
	// Only newly appended conversation/tool/turn records establish observed
	// activity. File mtime, startup replay and new-file backfills do not.
	if e.ObservationPhase == "update" && !replay && !e.UninterpretedRecord() {
		if observed, err := time.Parse(time.RFC3339Nano, e.ObservedAt); err == nil {
			previous, _ := time.Parse(time.RFC3339Nano, item.LastUpdateAt)
			if observed.After(previous) {
				item.LastUpdateAt = e.ObservedAt
			}
		}
	}
	entry.DurationMS = duration
	// Enforce metadata-only mode at the view boundary too.
	if !s.content {
		entry.Content, entry.Captured = "", false
		entry.AnswerHash = ""
		if entry.Request != nil {
			entry.Request.Content, entry.Request.Captured = "", false
		}
	}
	s.sequence++
	entry.Sequence = s.sequence
	if e.CaptureMode != "snapshot_observation" {
		item.LiveCount++
	}
	item.events = append(item.events, entry)
	if len(item.events) > maxSessionEvents {
		item.events[0] = Entry{}
		item.events = item.events[1:]
	}
	if e.CaptureMode == "snapshot_observation" {
		item.SnapshotCount = len(item.events)
	}
	s.order = append(s.order, struct {
		id  string
		seq uint64
	}{id, entry.Sequence})
	if len(s.order) > maxLiveEvents {
		old := s.order[0]
		s.order = s.order[1:]
		if previous := s.sessions[old.id]; previous != nil && len(previous.events) > 0 && previous.events[0].Sequence <= old.seq {
			previous.events[0] = Entry{}
			previous.events = previous.events[1:]
			if previous.CaptureMode == "snapshot_observation" {
				previous.SnapshotCount = len(previous.events)
				previous.SnapshotEvicted++
				previous.Metrics.Partial = true
			}
		}
	}
}

func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := Snapshot{Sessions: make([]Session, 0, len(s.sessions)), Roots: make([]Root, 0, len(s.roots)), Diagnostics: make(map[string]uint64), IncludeContent: s.content, StartedAt: s.started}
	for _, item := range s.sessions {
		copy := *item
		copy.Metrics = item.Metrics.summary()
		copy.MenuTarget = item.menuTarget()
		// A tab identifies a session at one source, even when the file is replaced.
		if item.SessionID != "" {
			copy.WorkspaceKey = sourceID(item.ID, item.SessionID)
		}
		copy.events = nil
		copy.Participants = nil
		copy.Delegations = nil
		result.Sessions = append(result.Sessions, copy)
	}
	for _, root := range s.roots {
		result.Roots = append(result.Roots, root)
	}
	for key, count := range s.diagnostics {
		result.Diagnostics[key] = count
	}
	sort.Slice(result.Sessions, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, result.Sessions[i].LastActivity)
		b, _ := time.Parse(time.RFC3339Nano, result.Sessions[j].LastActivity)
		if a.Equal(b) {
			return result.Sessions[i].ID < result.Sessions[j].ID
		}
		return a.After(b)
	})
	sort.Slice(result.Roots, func(i, j int) bool {
		a, b := result.Roots[i], result.Roots[j]
		if a.Agent == b.Agent {
			return a.Path < b.Path
		}
		return a.Agent < b.Agent
	})
	return result
}

func (s *Store) Session(id string) (Session, []Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.sessions[id]
	if !ok {
		return Session{}, nil, false
	}
	copy := *item
	copy.Metrics = item.Metrics.copy()
	copy.events = nil
	copy.Participants = append([]Participant(nil), item.Participants...)
	copy.Delegations = nil
	return copy, append([]Entry{}, item.events...), true
}
