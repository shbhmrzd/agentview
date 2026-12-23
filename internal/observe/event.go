package observe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
)

type Event struct {
	InputGroup string `json:"-"` // Opaque and scoped to one history reader.
	// First block of each JSONL data record only. Retain no raw bytes or public fingerprint.
	RecordDigest     [sha256.Size]byte `json:"-"`
	Metadata         *SourceMetadata   `json:"source_metadata,omitempty"`
	SnapshotCoverage *SnapshotCoverage `json:"snapshot_coverage,omitempty"`
	// RecordCWD is a directory explicitly reported on this native record.
	// Unlike WorkingDirectory it never carries over from inventory metadata.
	RecordCWD string `json:"-"`
	// OutlineAnchor identifies a recorded block across content-enabled history reads.
	// Request anchors also bind failed results to their paired request when available.
	OutlineAnchor   string `json:"-"`
	omitFromOutline bool
	// Decoded Claude completion evidence used while scanning history. The
	// original message/result remains Content; do not export a second payload.
	AgentReturn *AgentReturn `json:"-"`
	// CodexSpawnParentMatched records agreement between the top-level
	// and thread_spawn parent IDs and any duplicated task path.
	CodexSpawnParentMatched bool `json:"-"`
	CodexSpawnConflict      bool `json:"-"`
	// ClaudeLaunchID records a single structured launch identity only. It
	// cannot establish that a child's answer was returned or received.
	ClaudeLaunchID string `json:"-"`
	// Claude-only native details read by internal/verify; never exported.
	// NativeSubtype is an attachment record's attachment.type. ChangedFilePath
	// is an edited_text_file attachment's filename, set only with content.
	// ResultFilePath reports that the record-level toolUseResult of a record
	// with exactly one tool result is an object with a non-empty filePath.
	NativeSubtype   string `json:"-"`
	ChangedFilePath string `json:"-"`
	ResultFilePath  bool   `json:"-"`
	// WorkingDirectoryChanged reports a Codex thread_settings_applied record
	// whose cwd differs from the source's working directory. Read by
	// internal/verify; never exported.
	WorkingDirectoryChanged bool `json:"-"`

	Call              *CallEvidence `json:"correlation,omitempty"`
	PrecedingCalls    []string      `json:"preceding_calls,omitempty"`
	EvidenceGap       string        `json:"evidence_gap,omitempty"`
	ContentClipped    bool          `json:"content_clipped,omitempty"`
	nativeOutput      json.RawMessage
	RelatedAgentPaths []string       `json:"related_agent_paths,omitempty"`
	PartialRecord     bool           `json:"partial_record,omitempty"`
	RelatedAgentIDs   []string       `json:"related_agent_ids,omitempty"`
	Outcome           *Outcome       `json:"outcome,omitempty"`
	Communication     *Communication `json:"communication,omitempty"`
	Stats             *ReportedStats `json:"reported_stats,omitempty"`
	SessionTitle      string         `json:"session_title,omitempty"`
	TitleSource       string         `json:"session_title_source,omitempty"`
	AgentContext      AgentContext   `json:"agent_context,omitempty"`
	Usage             *TokenUsage    `json:"usage,omitempty"`
	UsageBasis        string         `json:"usage_basis,omitempty"`
	UsageID           string         `json:"usage_id,omitempty"`
	Coordination      *Coordination  `json:"coordination,omitempty"`
	Inherited         bool           `json:"inherited,omitempty"`
	SchemaVersion     int            `json:"schema_version"`
	ID                string         `json:"occurrence_id"`
	Agent             string         `json:"agent"`
	AdapterVersion    string         `json:"adapter_version"`
	Scope             string         `json:"scope"`
	SessionKey        string         `json:"session_key,omitempty"`
	SessionID         string         `json:"session_id,omitempty"`
	WorkingDirectory  string         `json:"working_directory,omitempty"`
	SourceModifiedAt  string         `json:"source_modified_at,omitempty"`
	GroupSessionID    string         `json:"group_session_id,omitempty"`
	NativeID          string         `json:"native_id,omitempty"`
	MessageID         string         `json:"message_id,omitempty"`
	NativeAgentID     string         `json:"native_agent_id,omitempty"`
	CheckpointReplay  *bool          `json:"checkpoint_replay,omitempty"`
	ParentID          string         `json:"parent_id,omitempty"`
	ParentThreadID    string         `json:"parent_thread_id,omitempty"`
	ForkedFromID      string         `json:"forked_from_id,omitempty"`
	SourceOrdinal     *uint64        `json:"source_ordinal,omitempty"`
	TurnID            string         `json:"turn_id,omitempty"`
	Kind              string         `json:"kind"`
	NativeType        string         `json:"native_type,omitempty"`
	ToolCallID        string         `json:"tool_call_id,omitempty"`
	ToolName          string         `json:"tool_name,omitempty"`
	IsError           *bool          `json:"is_error,omitempty"`
	OccurredAt        string         `json:"occurred_at,omitempty"`
	TimeStatus        string         `json:"time_status"`
	ObservedAt        string         `json:"observed_at"`
	Source            Source         `json:"source"`
	CaptureMode       string         `json:"capture_mode"`
	ObservationPhase  string         `json:"observation_phase,omitempty"`
	ExecutionState    string         `json:"execution_state"`
	ContentCaptured   bool           `json:"content_captured"`
	Content           string         `json:"content,omitempty"`
	Detail            string         `json:"detail,omitempty"`
}

// Preserve the exact recorded path or omit it. Truncating or cleaning it
// could make distinct directories look identical in a historical comparison.
func recordCWD(dir string) string {
	if len(dir) > 512 || !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir {
		return ""
	}
	for _, r := range dir {
		if !unicode.IsPrint(r) || r == '\uFFFD' || r == '\\' {
			return ""
		}
	}
	return dir
}

// Failed reports an explicit native error or a normalized failure outcome.
func (e Event) Failed() bool {
	return e.IsError != nil && *e.IsError || e.Outcome != nil && e.Outcome.Status == "failure"
}

// UninterpretedRecord marks a source gap that could hide a prompt or tool call.
// An intentionally ignored, recognized row does not break observed chronology.
func (e Event) UninterpretedRecord() bool {
	return strings.HasPrefix(e.Kind, "record.") && e.Kind != "record.ignored"
}

type AgentReturn struct {
	Status  string
	Content string
	CallID  string // Set only for a native background task notification.
}

// Normalizer owns attachment context; provider decoders own native semantics.
type Normalizer struct {
	info       AdapterInfo
	options    NormalizerOptions
	decoder    decoder
	generation int64
	calls      *CallTracker
}

type NormalizerOptions struct {
	// GroupToolInput is set only for a dedicated dashboard investigation.
	// The callback receives the complete native input, before display clipping.
	GroupToolInput     func(tool string, input []byte) string
	SnapshotWindow     *SnapshotWindow
	OutlineAnchorScope string // Live source generation shared by outline and jump readers.
	IncludeContent     bool
	EvidenceBudget     *EvidenceBudget
	Scope              string
}

func NewNormalizer(agent string, includeContent bool) (*Normalizer, error) {
	return NewNormalizerWithOptions(agent, NormalizerOptions{IncludeContent: includeContent})
}

func NewNormalizerWithOptions(agent string, options NormalizerOptions) (*Normalizer, error) {
	registration, ok := adapters[agent]
	if !ok {
		return nil, fmt.Errorf("unknown adapter %q; use agentview adapters", agent)
	}
	if options.Scope == "" {
		options.Scope = "local"
	}
	if options.SnapshotWindow != nil && registration.info.InputFormat != "snapshot" {
		return nil, fmt.Errorf("snapshot selection requires a snapshot adapter")
	}
	window, err := normalizeSnapshotWindow(options.SnapshotWindow)
	if err != nil {
		return nil, err
	}
	options.SnapshotWindow = window
	return &Normalizer{info: registration.info, options: options, decoder: registration.newDecoder(options), calls: NewCallTracker(options.EvidenceBudget)}, nil
}

func (n *Normalizer) Normalize(r Record, observedAt time.Time) []Event {
	if n.generation != r.Source.Generation {
		n.decoder.Reset()
		n.calls.Close()
		n.generation = r.Source.Generation
	}
	session, group := n.decoder.Context()
	captureMode := "file_observation"
	if n.info.InputFormat == "snapshot" {
		captureMode = "snapshot_observation"
	}
	base := Event{SchemaVersion: 1, Agent: n.info.Name, AdapterVersion: n.info.Version, Scope: n.options.Scope, Source: r.Source, ObservedAt: observedAt.UTC().Format(time.RFC3339Nano), TimeStatus: "missing", CaptureMode: captureMode, ExecutionState: "unknown", SessionID: session, GroupSessionID: group}
	var events []Event
	if r.Diagnostic != "" {
		base.Kind, base.Detail = r.Diagnostic, diagnosticDetail(r.Diagnostic)
		events = []Event{base}
		if r.Diagnostic == "record.oversized" {
			if decoder, ok := n.decoder.(interface{ DecodePartial(Record, Event) []Event }); ok {
				events = append(events, decoder.DecodePartial(r, base)...)
			}
		}

	} else {
		events = n.decoder.Decode(r, base)
	}
	for i := range events {
		events[i].WorkingDirectory = n.decoder.WorkingDirectory()
		events[i].AgentContext = n.decoder.DebugContext()
		if events[i].SessionID != "" {
			sum := sha256.Sum256([]byte(n.info.Name + "\x00" + n.options.Scope + "\x00" + events[i].SessionID))
			events[i].SessionKey = hex.EncodeToString(sum[:])
		}
	}
	events = identify(events, r, n.options.OutlineAnchorScope)
	for i := range events {
		e := &events[i]
		n.calls.Apply(e)
		// ACP terminal updates can omit the kind of a private tool call.
		// Status survives a missing match, but its text must not.
		if e.Agent == "grok" && e.Kind == "tool.result" && e.ContentCaptured &&
			(e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil) {
			e.Content, e.ContentCaptured, e.OutlineAnchor = "", false, ""
			e.Detail = "Result text omitted without a uniquely paired visible request."
		}
		if n.options.SnapshotWindow != nil && e.Kind == "tool.result" && e.Call != nil && e.Call.Status != "paired" {
			e.EvidenceGap = "Matching request unavailable in the selected snapshot window; inspect adjacent pages."
		}
		if e.Kind == "tool.result" && len(e.nativeOutput) > 0 {
			e.Outcome = executionOutcome(e.ToolName, e.nativeOutput)
			if e.Call != nil && e.Call.Status == "paired" {
				e.RelatedAgentIDs = spawnedIDs(e.ToolName, e.nativeOutput)
				e.RelatedAgentPaths = spawnedPaths(e.ToolName, e.nativeOutput)
			}
			if e.IsError != nil {
				e.Outcome = flagOutcome(e.IsError)
			}
			e.nativeOutput = nil
		}
		if e.Kind == "tool.result" && e.OutlineAnchor != "" {
			if !e.Failed() {
				e.OutlineAnchor = ""
			} else if e.Call != nil && e.Call.Request != nil {
				// The command and, for Codex, outcome interpretation can depend
				// on an earlier record even when the result bytes did not change.
				sum := sha256.Sum256([]byte(e.OutlineAnchor + "\x00" + e.Call.Request.OutlineAnchor))
				e.OutlineAnchor = hex.EncodeToString(sum[:])
			}
		}
		if e.Call != nil && (e.Call.Status == "ambiguous" || e.Call.Status == "duplicate_result") {
			e.RelatedAgentIDs = nil
			e.RelatedAgentPaths = nil
		}
	}
	return events
}

func setTimestamp(base *Event, value string) {
	if value == "" {
		return
	}
	base.TimeStatus = "invalid"
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		base.OccurredAt = t.UTC().Format(time.RFC3339Nano)
		base.TimeStatus = "source"
	}
}

func rawText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func invalid(e Event) Event {
	e.Kind = "record.invalid"
	e.Detail = "Malformed JSON or unsupported field shape; content omitted."
	return e
}
func unsupported(e Event) Event {
	e.Kind = "record.unsupported"
	e.Detail = "Record type is not interpreted by this adapter; content omitted."
	return e
}
func ignored(e Event) Event {
	e.Kind = "record.ignored"
	e.Detail = "Non-conversation, duplicate representation, or reasoning record intentionally omitted."
	return e
}

func identify(events []Event, r Record, outlineAnchorScope string) []Event {
	// Hash a potentially large record once, rather than once per message block.
	recordDigest := sha256.Sum256(r.Data)
	if len(events) > 0 && len(r.Data) > 0 && r.Source.Kind == "jsonl" {
		events[0].RecordDigest = recordDigest
	}
	for i := range events {
		h := sha256.New()
		position := i
		if r.Source.Kind == "jsonl" {
			events[i].Source.BlockIndex = i
		}
		if r.Source.Kind == "snapshot" && events[i].Source.ItemIndex != nil {
			position = *events[i].Source.ItemIndex + 1
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d\x00", events[i].Agent, events[i].Scope, r.Source.Path, r.Source.ReaderID, r.Source.Generation, r.Source.Offset, position)
		h.Write(recordDigest[:])
		h.Write([]byte(events[i].Kind))
		if r.Source.Kind == "snapshot" {
			h.Write([]byte(r.Source.Revision))
		}
		events[i].ID = hex.EncodeToString(h.Sum(nil))
		e := &events[i]
		if outlineAnchorScope == "" || !e.ContentCaptured || e.Inherited {
			continue
		}
		switch e.Kind {
		case "message.user":
			if e.omitFromOutline {
				continue
			}
		case "tool.requested", "tool.result":
		default:
			continue
		}
		h.Reset()
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00", outlineAnchorScope, e.Agent, e.SessionKey, r.Source.Path, r.Source.Offset, position)
		h.Write(recordDigest[:])
		if e.Kind != "message.user" {
			h.Write([]byte(e.Kind))
		}
		e.OutlineAnchor = hex.EncodeToString(h.Sum(nil))
	}
	return events
}

func diagnosticDetail(code string) string {
	switch code {
	case "snapshot.cursor_stale":
		return "Snapshot cursor belongs to another source or revision; start a new snapshot window. No page contents emitted."
	case "snapshot.cursor_invalid":
		return "Snapshot cursor position is outside this history; start a new snapshot window. No page contents emitted."
	case "source.replaced", "source.truncated", "source.rewritten":
		return "Source changed; started a new attachment generation. History may be missing or repeated."
	case "source.changed_during_read":
		return "Source changed while reading; this batch is not an atomic snapshot."
	case "record.oversized":
		return "Record exceeds the configured limit; discarding through the next newline."
	case "record.incomplete":
		return "Final record has no newline; deferred without parsing."
	case "source.unavailable":
		return "Source could not be opened/read; observation is degraded. No execution state is inferred."
	case "snapshot.invalid":
		return "Current document is not complete valid JSON; previous accepted snapshot retained."
	case "snapshot.unsupported":
		return "Current document does not match the supported provider snapshot schema; previous accepted snapshot retained."
	case "snapshot.oversized":
		return "Snapshot exceeds the configured byte limit; previous accepted snapshot retained."
	case "snapshot.unstable":
		return "Snapshot changed during the read; deferred until a stable observation."
	case "snapshot.recovered":
		return "Snapshot is readable again with the same accepted revision."
	default:
		return strings.ReplaceAll(code, ".", " ")
	}
}

func (n *Normalizer) Close() { n.calls.Close() }
