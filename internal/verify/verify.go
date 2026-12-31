// Package verify reports which recognized checks ran after the last recorded
// supported edit in one source. It reads normalized events only. It never
// judges whether a task is complete: a check outcome is recorded tool
// evidence, and anything the rules cannot see is reported as a gap.
package verify

import (
	"encoding/json"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

const SchemaVersion = 1

const Question = "After the last recorded supported edit before the anchor, which recognized checks ran, with what scope and outcome, and what could not be seen?"

// Per-scope statuses, relative to the last counted edit before the anchor.
const (
	PassingAfterLastEdit       = "passing_after_last_edit"
	PassingNoEditRecorded      = "passing_no_edit_recorded"
	FailingLatest              = "failing_latest"
	PassingPredatesEdit        = "passing_predates_edit"
	FailingPredatesEditNoRerun = "failing_predates_edit_no_rerun"
	RanNoTests                 = "ran_no_tests"
	OnlyAmbiguous              = "only_ambiguous"
)

// Check outcomes. Only pass, pass_cached, fail and ran_no_tests are established.
const (
	OutcomePass       = "pass"
	OutcomePassCached = "pass_cached"
	OutcomeFail       = "fail"
	OutcomeRanNoTests = "ran_no_tests"
	OutcomeAmbiguous  = "ambiguous"
	OutcomeNotResult  = "not_a_result"
)

// A single recorded script can expand into many checks. Each broad pass
// may also appear in many narrower rows. Bound the input to the matching
// stage and its expanded output independently of the JSONL read limits.
const (
	maxChecks          = 512
	maxEdits           = 2048
	maxScopes          = 128
	maxDisplayedChecks = 2048
	maxGaps            = 4096
	maxToolInput       = 64 << 10
	maxCommandBytes    = 8 << 10
	maxEditPaths       = 4096
	maxScopeArgs       = 128
)

// Gap types, in report order.
var gapDescriptions = []struct{ Type, Description string }{
	{"analysis_limit", "Analysis limit reached. Checks and edits withheld to avoid conclusions from partial evidence"},
	{"ambiguous_check", "Recognized check whose outcome is not established (pipeline, chain, redirection, wrapper, no-run flag, or nested in exec without a recorded exit code)"},
	{"not_a_check_result", "Check request without a usable result (background run, missing result, interruption or no outcome flag)"},
	{"nested_exec", "Codex exec script call that is not interpreted (dynamic argument, control flow, unknown tool or unscanned script)"},
	{"shell_edit_paths_unknown", "Shell command that can modify files; paths unknown"},
	{"edit_in_exec_paths_unknown", "apply_patch inside a Codex exec script without a literal patch; it counts as a possible edit with unknown paths"},
	{"external_file_change", "File changed outside the agent's edit tools (by the user, a formatter or a hook) after it was read"},
	{"unclassified_command", "Shell command not on the read-only allowlist"},
	{"concurrent_ordering", "Check and edit requested before either result was recorded; ordering not established"},
	{"edit_without_result", "Supported edit request without a recorded result; it counts as a possible edit and later checks are not ordered after it"},
	{"delegated_agent", "Delegated agent; its activity is in another source, which this report does not read"},
	{"partial_record", "Partial or incomplete record"},
	{"oversized_record", "Record over the size limit; not interpreted"},
	{"uninterpreted_record", "Invalid or unsupported record; it may hide a command or edit"},
	{"source_generation_change", "Source changed during observation; history may be missing or repeated"},
	{"metadata_only_input", "Tool payloads not captured; commands and paths unavailable"},
}

// Limits are always reported.
var limits = []string{
	"Unsupported edits and commands are not visible.",
	"One source only: parent and child agent sources are not combined in this version.",
	"Recognized checks are Go (go test/build/vet), Python (pytest), Rust (cargo test/check/clippy), JS/TS (npm/pnpm/yarn test, node --test, vitest, jest, playwright), and JVM (mvn, gradle); other runners are not recognized.",
	"Check outcomes are recorded tool evidence; AgentView does not judge whether the task is complete.",
	"Edit relevance is not inferred: path annotations lower a row's rank but never hide or resolve it.",
	"Claude outcomes use the recorded is_error flag, which is weaker than a process exit code.",
	"Codex exec scripts are read by a conservative scanner; values a script printed are weaker evidence than a native result.",
}

// Native record types that cannot carry a command or an edit. They are counted
// in ignored_record_types instead of being reported as gaps. Shapes were
// confirmed from the native formats: Claude top-level types, Claude attachment
// subtypes (attachment.type) and Codex record:payload types.
var inertRecordTypes = map[string]bool{
	// Claude Code bookkeeping records.
	"mode": true, "relocated": true, "file-history-delta": true, "file-history-snapshot": true,
	"api-request-route": true, "pr-link": true, "denial-counts": true, "isolation-latch": true,
	// Claude Code attachments: reminders, listings, settings and attached file
	// contents. Hook, queued-command, task, plugin and remote-session
	// attachments can record a command or outside work and stay gaps.
	"attachment:total_tokens_reminder": true, "attachment:silent_turn_reminder": true, "attachment:batching_reminder_sent": true,
	"attachment:critical_system_reminder": true, "attachment:ultra_effort_enter": true, "attachment:plan_mode": true, "attachment:auto_mode": true,
	"attachment:environment": true, "attachment:session_context": true, "attachment:date": true, "attachment:date_change": true,
	"attachment:model": true, "attachment:instructions": true, "attachment:sandbox_instructions": true, "attachment:credential_org": true,
	"attachment:command_permissions": true, "attachment:thinking_drop": true, "attachment:goal_status": true,
	"attachment:skill_listing": true, "attachment:invoked_skills": true, "attachment:dynamic_skill": true,
	"attachment:deferred_tools_record": true, "attachment:deferred_tools_delta": true, "attachment:mcp_instructions_delta": true, "attachment:agent_listing_delta": true,
	"attachment:file": true, "attachment:directory": true, "attachment:compact_file_reference": true, "attachment:at_mention_reference": true,
	// Codex settings, state snapshots, tool listings, usage and web searches.
	"event_msg:thread_settings_applied": true, "event_msg:raw_response_completed": true, "event_msg:thread_goal_updated": true, "world_state": true,
	"response_item:additional_tools": true, "response_item:web_search_call": true, "response_item:configuration_update": true,
}

// pairingNeutral reports whether an unsupported record cannot carry a tool
// request or result: an inert record, or a Claude attachment.
func pairingNeutral(e observe.Event) bool {
	return e.Kind == "record.unsupported" && (inertRecordTypes[recordType(e)] || e.Agent == "claude" && e.NativeType == "attachment")
}

// recordType names an unsupported record by its native type, with the Claude
// attachment subtype.
func recordType(e observe.Event) string {
	t := strings.TrimSuffix(e.NativeType, ":")
	if e.Agent == "claude" && t == "attachment" && e.NativeSubtype != "" {
		t += ":" + e.NativeSubtype
	}
	return t
}

type Report struct {
	ScopeTransitions     []ScopeTransition `json:"scope_transitions,omitempty"`
	SchemaVersion        int               `json:"schema_version"`
	Question             string            `json:"question"`
	Source               SourceInfo        `json:"source"`
	Anchor               Anchor            `json:"anchor"`
	LastEdit             *Edit             `json:"last_edit"`
	NoCheckAfterLastEdit bool              `json:"no_check_after_last_edit"`
	Scopes               []ScopeRow        `json:"scopes"`
	Edits                []Edit            `json:"edits"`
	Gaps                 []GapGroup        `json:"gaps"`
	ContextCompactions   []Ref             `json:"context_compactions"`
	IgnoredRecordTypes   map[string]int    `json:"ignored_record_types"`
	Limits               []string          `json:"limits"`
}

type SourceInfo struct {
	Path  string `json:"path"`
	Agent string `json:"agent"`
}

// Anchor is the last recorded assistant message, or the end of the source when
// there is none or tool activity follows it (the session ended mid-turn, or
// the message was a progress note).
type Anchor struct {
	Kind    string `json:"kind"` // message.assistant, agent.message or end_of_source
	Ref     Ref    `json:"ref"`
	Reason  string `json:"reason,omitempty"`
	Message *Ref   `json:"last_assistant_message,omitempty"` // Set when tool activity follows it.
}

// Ref cites a normalized event's source position. It is not a stable ID.
type Ref struct {
	Path       string `json:"path"`
	Generation int64  `json:"generation"`
	Offset     int64  `json:"offset"`
	EndOffset  int64  `json:"end_offset"`
	Kind       string `json:"kind"`
	ToolName   string `json:"tool_name,omitempty"`
	CallID     string `json:"call_id,omitempty"`
}

type Check struct {
	Command      string `json:"command"`
	Scope        Scope  `json:"scope"`
	Outcome      string `json:"outcome"`
	OutcomeBasis string `json:"outcome_basis,omitempty"`
	ExitCode     *int   `json:"exit_code,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Request      Ref    `json:"request"`
	Result       *Ref   `json:"result,omitempty"`
	req, res     int    // Ordering positions; res == req without a result.
	nested       bool   // Inside a Codex exec script; req is the exec request.
	seq          int    // Call order inside the script.
	straight     bool   // The script runs its calls in textual order.
}

func (c Check) established() bool {
	switch c.Outcome {
	case OutcomePass, OutcomePassCached, OutcomeFail, OutcomeRanNoTests:
		return true
	}
	return false
}

func (c Check) passed() bool { return c.Outcome == OutcomePass || c.Outcome == OutcomePassCached }

type CheckEntry struct {
	Check
	Relation        string   `json:"relation_to_last_edit"` // after_last_edit, predates_last_edit, ordering_not_established or no_edit_recorded
	ViaBroaderScope bool     `json:"via_broader_scope,omitempty"`
	Latest          bool     `json:"latest,omitempty"`
	Notes           []string `json:"notes,omitempty"`
}

type ScopeRow struct {
	Status      string   `json:"status"`
	Scope       Scope    `json:"scope"`
	Narrow      bool     `json:"narrow"`
	Annotations []string `json:"annotations,omitempty"`
	// UnseenChangeAfter is set when a shell command that can modify files or
	// a change outside the agent's edit tools follows the latest established
	// check. Such changes are gaps, not counted edits, so the status is kept.
	UnseenChangeAfter bool         `json:"unseen_change_after_latest,omitempty"`
	Checks            []CheckEntry `json:"checks"`
	first             int
}

type Edit struct {
	Tool         string   `json:"tool"`
	Paths        []string `json:"paths"`
	Status       string   `json:"status"` // tool_success, failed or outcome_unknown
	OutcomeBasis string   `json:"outcome_basis,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	Counted      bool     `json:"counted"`
	Request      Ref      `json:"request"`
	Result       *Ref     `json:"result,omitempty"`
	req          int
	end          int
	nested       bool
	seq          int
	straight     bool
}

type GapGroup struct {
	Type             string    `json:"type"`
	Description      string    `json:"description"`
	Count            int       `json:"count"`
	HighlightedCount int       `json:"highlighted_count"`
	Items            []GapItem `json:"items"`
}

type GapItem struct {
	Ref         Ref    `json:"ref"`
	Detail      string `json:"detail,omitempty"`
	Highlighted bool   `json:"highlighted"`
}

type gap struct {
	typ, detail string
	at          int
	// Possible file change outside the counted edits: a shell command that
	// can modify files, a change outside the agent's edit tools or a hook. end
	// is the last position at which it may have happened: its result, or the
	// anchor when it has none or its exec script was still running.
	change bool
	end    int
	marks  bool // It follows the latest check of a row (unseen_change_after_latest).
}

func (a *analysis) addGap(typ, detail string, at int) {
	a.gaps = append(a.gaps, gap{typ: typ, detail: detail, at: at, end: at})
}

// addChange records a possible file change that may have happened at any
// point from at to end.
func (a *analysis) addChange(typ, detail string, at, end int) {
	a.gaps = append(a.gaps, gap{typ: typ, detail: detail, at: at, end: max(at, end), change: true})
}

// stop records only the first limit. The final report retains its anchor,
// but no partial verdicts or extrapolated results.
func (a *analysis) stop(i int, reason string) {
	if a.limit == nil {
		a.limit = &gap{typ: "analysis_limit", detail: reason, at: i, end: i}
	}
}

type analysis struct {
	limit   *gap
	events  []observe.Event
	anchor  int
	message int         // Last assistant message, or -1.
	result  map[int]int // Request index to paired result index.
	checks  []Check
	edits   []Edit
	gaps    []gap
	compact []Ref
	ignored map[string]int
}

// Analyze projects one source's normalized events. Events are ordered by
// (generation, byte offset); records sharing an offset keep their order.
func Analyze(events []observe.Event) Report {
	sorted := make([]observe.Event, 0, len(events))
	for _, e := range events {
		if !e.Inherited && e.Kind != "record.ignored" {
			sorted = append(sorted, e)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i].Source, sorted[j].Source
		if a.Generation != b.Generation {
			return a.Generation < b.Generation
		}
		return a.Offset < b.Offset
	})
	var directory recordedDirectory
	for i := range sorted {
		if sorted[i].Source.Kind == "jsonl" {
			sorted[i].WorkingDirectory = directory.next(&sorted[i])
		}
	}
	a := &analysis{events: sorted, anchor: len(sorted), message: -1, result: map[int]int{}, ignored: map[string]int{}}
	for i := len(sorted) - 1; i >= 0; i-- {
		if sorted[i].Kind == "message.assistant" || sorted[i].Kind == "agent.message" {
			a.anchor, a.message = i, i
			break
		}
	}
	// A tool request after the last assistant message, or in the same record,
	// means that message did not end the turn. Anchoring there would hide the
	// trailing edits and checks, so the anchor becomes the end of the source.
	if m := a.message; m >= 0 {
		for i := range sorted {
			at := sorted[i].Source
			if sorted[i].Kind == "tool.requested" && (i > m || at.Generation == sorted[m].Source.Generation && at.Offset == sorted[m].Source.Offset) {
				a.anchor = len(sorted)
				break
			}
		}
	}
	a.scan()
	r := a.report()
	if a.limit != nil {
		r.LastEdit = nil
		r.NoCheckAfterLastEdit = false
		r.Edits = []Edit{}
		r.Scopes = []ScopeRow{}
		r.ContextCompactions = []Ref{}
		r.IgnoredRecordTypes = map[string]int{}
		a.gaps = []gap{*a.limit}
		r.Gaps = a.groups(-1)
	}
	return r
}

// WithSource fills the source identity when the events carry none, for
// example an empty file.
func (r Report) WithSource(path, agent string) Report {
	if r.Source.Path == "" {
		r.Source.Path = path
	}
	if r.Source.Agent == "" {
		r.Source.Agent = agent
	}
	if r.Anchor.Ref.Path == "" {
		r.Anchor.Ref.Path = r.Source.Path
	}
	return r
}

func ref(e observe.Event) Ref {
	return Ref{Path: e.Source.Path, Generation: e.Source.Generation, Offset: e.Source.Offset, EndOffset: e.Source.EndOffset, Kind: e.Kind, ToolName: e.ToolName, CallID: e.ToolCallID}
}

func (a *analysis) scan() {
	type key struct {
		gen, off int64
		id       string
	}
	requests := map[key]int{}
	metadataOnly := -1
	// The normalizer stops pairing at any uninterpreted record. A record that
	// cannot carry a tool request or result does not hide one, so a request
	// and result whose call ID occurs exactly once each are paired across it.
	type callKey struct {
		gen         int64
		session, id string
	}
	callKeyOf := func(e observe.Event) callKey { return callKey{e.Source.Generation, e.SessionKey, e.ToolCallID} }
	idCount := map[callKey][2]int{}
	blocking := make([]int, len(a.events)+1) // Prefix count of records that may hide a call.
	for i, e := range a.events {
		if len(e.ToolCallID)+len(e.ToolName)+len(e.WorkingDirectory) > maxCommandBytes {
			a.stop(i, "tool identifier or working directory is too long")
			return
		}
		blocking[i+1] = blocking[i]
		if e.UninterpretedRecord() && !pairingNeutral(e) {
			blocking[i+1]++
		}
		if e.ToolCallID == "" {
			continue
		}
		c := idCount[callKeyOf(e)]
		switch e.Kind {
		case "tool.requested":
			c[0]++
		case "tool.result":
			c[1]++
		}
		idCount[callKeyOf(e)] = c
	}
	lastRequest := map[callKey]int{}
	for i, e := range a.events {
		if i > 0 && e.Source.Generation != a.events[i-1].Source.Generation {
			a.addGap("source_generation_change", "generation "+strconv.FormatInt(e.Source.Generation, 10), i)
		}
		// Source diagnostics are reported even after the anchor: a trailing
		// partial record may be the message being written.
		switch {
		case e.Kind == "record.incomplete" || e.PartialRecord:
			a.addGap("partial_record", e.Kind, i)
		case e.Kind == "record.oversized":
			a.addGap("oversized_record", e.Kind, i)
		case e.Kind == "record.unsupported" && inertRecordTypes[recordType(e)] && !e.WorkingDirectoryChanged:
			a.ignored[recordType(e)]++
		case e.Kind == "record.unsupported" && recordType(e) == "attachment:edited_text_file":
			a.addChange("external_file_change", e.ChangedFilePath, i, i)
		case e.Kind == "record.unsupported" && e.Agent == "claude" && strings.HasPrefix(recordType(e), "attachment:hook_"):
			// A hook command ran and could modify files.
			a.addChange("uninterpreted_record", e.Kind+" "+recordType(e), i, i)
		case e.WorkingDirectoryChanged:
			a.addGap("uninterpreted_record", e.Kind+" "+recordType(e)+" (working directory changed)", i)
		case e.UninterpretedRecord():
			a.addGap("uninterpreted_record", e.Kind+" "+recordType(e), i)
		case strings.HasPrefix(e.Kind, "source.") && e.Kind != "source.ready" && e.Kind != "source.discovered" && e.Kind != "source.available":
			a.addGap("source_generation_change", e.Kind, i)
		}
		if len(a.gaps) > maxGaps {
			a.stop(i, "too many evidence gaps")
			return
		}
		if i >= a.anchor {
			continue
		}
		switch e.Kind {
		case "context.compacted":
			a.compact = append(a.compact, ref(e))
		case "tool.requested":
			if !e.ContentCaptured && metadataOnly < 0 {
				metadataOnly = i
			}
			if e.ToolCallID != "" {
				requests[key{e.Source.Generation, e.Source.Offset, e.ToolCallID}] = i
				lastRequest[callKeyOf(e)] = i
			}
		case "tool.result":
			// A streaming tracker cannot retract an earlier pair if a later
			// record reuses the ID. Recheck uniqueness over this whole snapshot.
			if idCount[callKeyOf(e)] != [2]int{1, 1} {
				continue
			}
			if e.Call != nil && e.Call.Status == "paired" && e.Call.Request != nil {
				r := e.Call.Request.Source
				if j, ok := requests[key{r.Generation, r.Offset, e.ToolCallID}]; ok {
					a.result[j] = i
				}
			} else if j, ok := lastRequest[callKeyOf(e)]; ok && e.Call != nil && e.Call.Status == "missing" && blocking[i] == blocking[j+1] {
				if _, paired := a.result[j]; !paired {
					a.result[j] = i
				}
			}
		}
	}
	if metadataOnly >= 0 {
		a.addGap("metadata_only_input", "", metadataOnly)
	}
	paths := 0
	for i := 0; i < a.anchor; i++ {
		if a.events[i].Kind == "tool.requested" && a.events[i].ContentCaptured {
			oldEdits, oldChecks := len(a.edits), len(a.checks)
			a.request(i)
			for _, e := range a.edits[oldEdits:] {
				paths += len(e.Paths)
			}
			for _, c := range a.checks[oldChecks:] {
				s := c.Scope
				if len(s.Packages)+len(s.Filters)+len(s.Env) > maxScopeArgs || len(s.key()) > maxCommandBytes {
					a.stop(i, "check scope is too large")
				}
			}
			switch {
			case len(a.checks) > maxChecks:
				a.stop(i, "too many checks")
			case len(a.edits) > maxEdits || paths > maxEditPaths:
				a.stop(i, "too many edits or edit paths")
			case len(a.gaps) > maxGaps:
				a.stop(i, "too many evidence gaps")
			}
			if a.limit != nil {
				return
			}
		}
	}
}

func baseName(tool string) string { return tool[strings.LastIndex(tool, ".")+1:] }

func (a *analysis) request(i int) {
	e := a.events[i]
	tool := baseName(e.ToolName)
	switch tool {
	case "exec", "Bash", "exec_command", "shell", "local_shell":
		if len(e.Content) > maxToolInput {
			a.stop(i, "shell or script input is too large")
			return
		}
	}
	switch {
	case e.Agent == "claude" && tool == "Bash":
		var args struct {
			Command    string `json:"command"`
			Background bool   `json:"run_in_background"`
		}
		if !shellArguments(e.Content, "command", "run_in_background") || json.Unmarshal([]byte(e.Content), &args) != nil || args.Command == "" {
			a.addGap("unclassified_command", "Bash arguments not recognized", i)
			return
		}
		a.shell(i, args.Command, e.WorkingDirectory, args.Background)
	case e.Agent == "codex" && (tool == "exec_command" || tool == "shell" || tool == "local_shell"):
		var args struct {
			Cmd     json.RawMessage `json:"cmd"`
			Command json.RawMessage `json:"command"`
			Workdir string          `json:"workdir"`
		}
		if !shellArguments(e.Content, "cmd", "command", "workdir") || json.Unmarshal([]byte(e.Content), &args) != nil || len(args.Command) > 0 && len(args.Cmd) > 0 {
			a.addGap("unclassified_command", tool+" arguments not recognized", i)
			return
		}
		cmd := shellText(args.Cmd)
		if cmd == "" {
			cmd = shellText(args.Command)
		}
		if cmd == "" {
			a.addGap("unclassified_command", tool+" arguments not recognized", i)
			return
		}
		dir := e.WorkingDirectory
		if args.Workdir != "" {
			dir = resolve(e.WorkingDirectory, args.Workdir)
		}
		a.shell(i, cmd, dir, false)
	case e.Agent == "codex" && tool == "exec":
		a.exec(i)
	case e.Agent == "codex" && tool == "write_stdin":
		a.addGap("unclassified_command", "write_stdin to a running process", i)
	case e.Agent == "claude" && (tool == "Edit" || tool == "Write" || tool == "MultiEdit" || tool == "NotebookEdit"):
		var args struct {
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
		}
		_ = json.Unmarshal([]byte(e.Content), &args)
		p := args.FilePath
		if tool == "NotebookEdit" {
			p = args.NotebookPath
		}
		var paths []string
		if p != "" {
			paths = []string{resolve(e.WorkingDirectory, p)}
		}
		a.edit(i, tool, paths)
	case e.Agent == "codex" && tool == "apply_patch":
		a.edit(i, tool, patchPaths(e.Content, e.WorkingDirectory))
	case tool == "Task" || tool == "Agent" || tool == "spawn_agent":
		a.addGap("delegated_agent", tool, i)
	}
}

// Codex shell arguments are a string or an argv array. An argv array is
// rejoined with quoting so wrappers such as bash -lc stay visible.
func shellText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var argv []string
	if json.Unmarshal(raw, &argv) != nil {
		return ""
	}
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		if arg != "" && strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=") == "" {
			quoted[i] = arg
		}
	}
	return strings.Join(quoted, " ")
}

func excerpt(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return s
}

func (a *analysis) shell(i int, cmd, dir string, background bool) {
	c := classify(cmd, dir)
	if c.mutator != "" {
		// Without a result the command may have run at any point before the
		// anchor.
		end := a.anchor
		if j, ok := a.result[i]; ok {
			end = j
		}
		a.addChange("shell_edit_paths_unknown", c.mutator, i, end)
	}
	if c.unknown != "" {
		a.addGap("unclassified_command", c.unknown, i)
	}
	if !c.check {
		return
	}
	check := Check{Command: excerpt(cmd), Scope: c.scope, Request: ref(a.events[i]), req: i, res: i}
	a.attachResult(&check)
	switch {
	case background:
		check.Outcome, check.Reason = OutcomeNotResult, "background run; the result is a launch notice"
	case !c.strict:
		check.Outcome = OutcomeAmbiguous
		check.Reason = c.reason
	case check.Result == nil:
		check.Outcome, check.Reason = OutcomeNotResult, "no result recorded before the anchor"
	default:
		a.outcome(&check, c.jsonOutput)
	}
	switch check.Outcome {
	case OutcomeAmbiguous:
		a.addGap("ambiguous_check", check.Reason, i)
	case OutcomeNotResult:
		a.addGap("not_a_check_result", check.Reason, i)
	}
	a.checks = append(a.checks, check)
}

func (a *analysis) attachResult(c *Check) {
	if j, ok := a.result[c.req]; ok {
		r := ref(a.events[j])
		c.Result, c.res = &r, j
		if o := a.events[j].Outcome; o != nil {
			c.ExitCode = o.ExitCode
		}
	}
}

var claudeNotResult = []string{"doesn't want to proceed with this tool use", "[Request interrupted by user", "Command was manually backgrounded", "Command running in background with ID:", "Command timed out after"}

func (a *analysis) outcome(c *Check, jsonOutput bool) {
	r := a.events[c.res]
	text := resultText(r.Content)
	failed := false
	if r.Agent == "claude" {
		c.OutcomeBasis = "claude_is_error"
		if r.IsError == nil {
			c.Outcome, c.Reason, c.OutcomeBasis = OutcomeNotResult, "no is_error flag recorded", ""
			return
		}
		for _, marker := range claudeNotResult {
			if strings.Contains(text, marker) {
				c.Outcome, c.Reason = OutcomeNotResult, "interrupted, denied, timed out or moved to the background"
				return
			}
		}
		failed = *r.IsError
	} else {
		o := r.Outcome
		if o != nil && o.Status == "success" && !consistentProcessEnvelope(r.Content) {
			c.Outcome, c.Reason = OutcomeAmbiguous, "conflicting or missing process evidence"
			return
		}
		if o == nil || o.Status == "unknown" {
			c.Outcome, c.Reason = OutcomeNotResult, "no recorded exit code"
			return
		}
		c.OutcomeBasis = "recorded_process_exit"
		if o.ExitCode == nil {
			c.OutcomeBasis = "native_is_error"
		}
		failed = o.Status == "failure"
	}
	applyCheckResult(c, failed, text, jsonOutput)
}

// goResult applies the go output rules to a recorded status.
func goResult(c *Check, failed bool, text string, jsonOutput bool) {
	switch {
	case failed:
		c.Outcome = OutcomeFail
	case c.Scope.Tool != "go test":
		c.Outcome = OutcomePass
	case hasFilter(c.Scope, "-list"):
		c.Outcome, c.Reason = OutcomeRanNoTests, "go test -list lists tests without running them"
	default:
		if jsonOutput {
			text = goTestJSONText(text)
		}
		c.Outcome, c.Reason = goTestOutcome(text)
	}
}

// Match the runner's package summary, not an arbitrary line starting
// with "ok". A recorded exit code alone cannot establish that tests ran.
var goFailureMarker = regexp.MustCompile(`(?m)^[ \t]*(?:FAIL(?:\s|$)|--- FAIL:)`)
var clippedOutput = regexp.MustCompile(`(?m)^Warning: truncated output|Output truncated\b|…[0-9]+ tokens truncated…`)
var goPackageSummary = regexp.MustCompile(`^ok[ \t]+\S+[ \t]+([0-9]+(?:\.[0-9]+)?s|\(cached\))(?:[ \t]+coverage:.*)?$`)

func goTestOutcome(text string) (string, string) {
	if goFailureMarker.MatchString(text) || clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated or contradicts the recorded success"
	}
	ran, cached := false, false
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "[no tests to run]") {
			continue
		}
		if match := goPackageSummary.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			ran = true
			cached = cached || match[1] == "(cached)"
		}
	}
	switch {
	case cached:
		return OutcomePassCached, "go test reported a cached result"
	case ran:
		return OutcomePass, ""
	case strings.Contains(text, "no test files") || strings.Contains(text, "no tests to run"):
		return OutcomeRanNoTests, "go test reported no test files or no tests to run"
	}
	return OutcomeNotResult, "no go test package result line in the output"
}

// goTestJSONText rebuilds the printed output of go test -json from the Output
// fields of its events. Lines that are not events are kept as they are.
func goTestJSONText(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		var event struct {
			Output *string `json:"Output"`
			Action string  `json:"Action"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &event) == nil {
			if event.Action == "fail" || event.Action == "build-fail" {
				return "FAIL"
			}
			if event.Output != nil {
				b.WriteString(*event.Output)
			}
			continue
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// resultText extracts printed output from the supported result envelopes.
func resultText(content string) string {
	var object struct {
		Output *string `json:"output"`
	}
	if json.Unmarshal([]byte(content), &object) == nil && object.Output != nil {
		return *object.Output
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(content), &blocks) == nil {
		parts := make([]string, len(blocks))
		for i, b := range blocks {
			parts[i] = b.Text
		}
		return strings.Join(parts, "\n")
	}
	return content
}

func patchPaths(content, dir string) []string {
	text := content
	var args struct {
		Input string `json:"input"`
		Patch string `json:"patch"`
	}
	if json.Unmarshal([]byte(content), &args) == nil {
		text = args.Input + args.Patch
	}
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		for _, header := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
			if p, ok := strings.CutPrefix(line, header); ok && strings.TrimSpace(p) != "" {
				paths = append(paths, resolve(dir, strings.TrimSpace(p)))
				if len(paths) > maxEditPaths {
					return paths
				}
			}
		}
	}
	return paths
}

func (a *analysis) edit(i int, tool string, paths []string) {
	e := Edit{Tool: tool, Paths: paths, Status: "outcome_unknown", Counted: true, Request: ref(a.events[i]), req: i, end: i}
	if e.Paths == nil {
		e.Paths = []string{}
	}
	j, ok := a.result[i]
	if !ok {
		// Without a result the edit may have completed at any point before the
		// anchor, so no later check is ordered after it.
		e.end = a.anchor
		a.addGap("edit_without_result", tool, i)
	}
	if ok {
		r := a.events[j]
		rr := ref(r)
		e.Result, e.end = &rr, j
		basis := "native_is_error"
		switch {
		case r.Agent == "claude" && r.IsError != nil:
			basis = "claude_is_error"
		case r.IsError == nil && r.Outcome != nil && r.Outcome.ExitCode != nil:
			basis = "recorded_process_exit"
		}
		switch {
		case r.Failed():
			e.Status, e.Counted, e.OutcomeBasis = "failed", false, basis
		case r.IsError != nil || r.Outcome != nil && r.Outcome.Status == "success":
			e.Status, e.OutcomeBasis = "tool_success", basis
		case r.Agent == "claude" && r.ResultFilePath:
			// Successful Claude edits carry no is_error flag; the record-level
			// result names the edited file instead.
			e.Status, e.OutcomeBasis = "tool_success", "claude_tool_use_result"
		}
	}
	a.edits = append(a.edits, e)
}

// order places check c relative to edit e. after means c was requested after
// e's result; concurrent means neither order is established. Calls in one
// exec script share its record: they are ordered by their textual position
// only when the script runs every call as an awaited top-level statement.
func order(c Check, e Edit) (after, concurrent bool) {
	if c.nested && e.nested && c.req == e.req {
		if c.straight && e.straight {
			return c.seq > e.seq, false
		}
		return false, true
	}
	if c.req > e.end {
		return true, false
	}
	return false, c.res >= e.req
}

// relation places a check relative to the counted edits.
func (a *analysis) relation(c Check) (string, bool) {
	counted, after, concurrent := false, true, false
	for _, e := range a.edits {
		if !e.Counted {
			continue
		}
		counted = true
		if af, conc := order(c, e); !af {
			after = false
			concurrent = concurrent || conc
		}
	}
	switch {
	case !counted:
		return "no_edit_recorded", false
	case after:
		return "after_last_edit", false
	case concurrent:
		return "ordering_not_established", true
	}
	return "predates_last_edit", false
}

func (a *analysis) report() Report {
	r := Report{SchemaVersion: SchemaVersion, Question: Question, Edits: a.edits, Limits: limits, ContextCompactions: a.compact, Scopes: []ScopeRow{}, Gaps: []GapGroup{}, IgnoredRecordTypes: a.ignored}
	if r.Edits == nil {
		r.Edits = []Edit{}
	}
	if r.ContextCompactions == nil {
		r.ContextCompactions = []Ref{}
	}
	if len(a.events) > 0 {
		r.Source = SourceInfo{Path: a.events[0].Source.Path, Agent: a.events[0].Agent}
	}
	if a.anchor < len(a.events) {
		r.Anchor = Anchor{Kind: a.events[a.anchor].Kind, Ref: ref(a.events[a.anchor])}
	} else {
		r.Anchor = Anchor{Kind: "end_of_source", Ref: Ref{Path: r.Source.Path, Kind: "end_of_source"}, Reason: "no assistant message recorded"}
		if a.message >= 0 {
			m := ref(a.events[a.message])
			r.Anchor.Reason, r.Anchor.Message = "tool activity follows the last assistant message", &m
		}
		if n := len(a.events); n > 0 {
			last := a.events[n-1].Source
			r.Anchor.Ref.Generation, r.Anchor.Ref.Offset, r.Anchor.Ref.EndOffset = last.Generation, last.EndOffset, last.EndOffset
		}
	}
	if a.limit != nil {
		return r
	}
	lastReq := -1
	for i := range a.edits {
		// Edits in one exec script share its request; the later call wins.
		if a.edits[i].Counted && a.edits[i].req >= lastReq {
			lastReq = a.edits[i].req
			e := a.edits[i]
			r.LastEdit = &e
		}
	}
	r.NoCheckAfterLastEdit = r.LastEdit != nil
	for _, c := range a.checks {
		if rel, concurrent := a.relation(c); c.established() && rel == "after_last_edit" {
			r.NoCheckAfterLastEdit = false
		} else if concurrent && c.established() {
			a.addGap("concurrent_ordering", "check "+c.Scope.Tool+" overlaps an edit", c.req)
		}
	}
	if len(a.gaps) > maxGaps {
		a.stop(a.gaps[maxGaps].at, "too many evidence gaps")
		return r
	}
	r.Scopes = a.rows()
	if a.limit == nil {
		r.ScopeTransitions = a.scopeTransitions()
	}
	r.Gaps = a.groups(lastReq)
	return r
}

// afterEdit is false for checks that predate a counted edit or whose order
// relative to one is not established; both count as not after the edit.
func afterEdit(relation string) bool {
	return relation == "after_last_edit" || relation == "no_edit_recorded"
}

func (a *analysis) rows() []ScopeRow {
	byKey := map[string]int{}
	var rows []ScopeRow
	keys := make([]string, len(a.checks))
	for i, c := range a.checks {
		k := c.Scope.key()
		keys[i] = k
		if _, ok := byKey[k]; !ok {
			if len(rows) == maxScopes {
				a.stop(c.req, "too many distinct scopes")
				return nil
			}
			byKey[k] = len(rows)
			rows = append(rows, ScopeRow{Scope: c.Scope, Narrow: c.Scope.Narrow(), first: c.req})
		}
	}
	displayed := 0
	for ri := range rows {
		row := &rows[ri]
		var candidates []Check
		for ci, c := range a.checks {
			own := byKey[keys[ci]] == ri
			broader := c.passed() && c.Scope.covers(row.Scope)
			if !own && !broader {
				continue
			}
			displayed++
			if displayed > maxDisplayedChecks {
				a.stop(c.req, "too many checks projected across scopes")
				return nil
			}
			rel, _ := a.relation(c)
			entry := CheckEntry{Check: c, Relation: rel, ViaBroaderScope: !own}
			row.Checks = append(row.Checks, entry)
			if own && c.established() {
				candidates = append(candidates, c)
			}
		}
		sort.SliceStable(row.Checks, func(i, j int) bool { return row.Checks[i].req < row.Checks[j].req })
		latest := -1
		for i, entry := range row.Checks {
			// A pass at a broader scope is context only. It cannot establish
			// that a particular test was selected or a nested module visited.
			if entry.ViaBroaderScope {
				continue
			}
			if entry.established() && (latest < 0 || entry.res > row.Checks[latest].res ||
				entry.res == row.Checks[latest].res && entry.req == row.Checks[latest].req && entry.straight && entry.seq > row.Checks[latest].seq) {
				latest = i
			}
			if entry.established() && !afterEdit(entry.Relation) && a.laterMatch(entry.Check, candidates) {
				row.Checks[i].Notes = append(row.Checks[i].Notes, "later_matching_check_recorded")
			}
		}
		if latest < 0 {
			row.Status = OnlyAmbiguous
			continue
		}
		row.Checks[latest].Latest = true
		l := row.Checks[latest]
		after := afterEdit(l.Relation)
		switch {
		case l.Outcome == OutcomeRanNoTests:
			row.Status = RanNoTests
		case l.passed() && l.Relation == "no_edit_recorded":
			row.Status = PassingNoEditRecorded
		case l.passed() && after:
			row.Status = PassingAfterLastEdit
		case l.passed():
			row.Status = PassingPredatesEdit
		case after:
			row.Status = FailingLatest
		default:
			row.Status = FailingPredatesEditNoRerun
		}
		if !after {
			row.Annotations = a.annotations(l.Check)
		}
		// A possible change may follow the check when it was requested at or
		// after the check's request, or may still have been running then.
		for gi, g := range a.gaps {
			if g.change && g.end >= l.req && g.at < len(a.events) {
				row.UnseenChangeAfter = true
				a.gaps[gi].marks = true
			}
		}
	}
	rank := map[string]int{FailingLatest: 0, FailingPredatesEditNoRerun: 1, PassingPredatesEdit: 2, RanNoTests: 3, OnlyAmbiguous: 4, PassingAfterLastEdit: 5, PassingNoEditRecorded: 5}
	sort.SliceStable(rows, func(i, j int) bool {
		if rank[rows[i].Status] != rank[rows[j].Status] {
			return rank[rows[i].Status] < rank[rows[j].Status]
		}
		if (len(rows[i].Annotations) > 0) != (len(rows[j].Annotations) > 0) {
			return len(rows[i].Annotations) == 0
		}
		return rows[i].first < rows[j].first
	})
	if rows == nil {
		rows = []ScopeRow{}
	}
	return rows
}

// laterMatch reports whether a counted edit follows c and a matching check
// with an established outcome was recorded after that edit.
func (a *analysis) laterMatch(c Check, candidates []Check) bool {
	for _, e := range a.edits {
		if after, _ := order(c, e); !e.Counted || after {
			continue
		}
		for _, later := range candidates {
			if after, _ := order(later, e); after {
				return true
			}
		}
		return false
	}
	return false
}

var nonCode = map[string]bool{".md": true, ".markdown": true, ".txt": true, ".rst": true, ".adoc": true}

// annotations describe the edits that followed a stale check. They lower the
// row's rank; dependencies, embeds and testdata keep relevance undecidable.
func (a *analysis) annotations(c Check) []string {
	var paths []string
	for _, e := range a.edits {
		if after, _ := order(c, e); !e.Counted || after {
			continue // This edit precedes the check.
		}
		if len(e.Paths) == 0 {
			return nil
		}
		paths = append(paths, e.Paths...)
	}
	if len(paths) == 0 {
		return nil
	}
	allNonCode, outsideWorkdir, outsidePackages := true, path.IsAbs(c.Scope.Workdir) && c.Scope.Command == "", c.Scope.Command == ""
	dirs := c.Scope.packageDirs()
	for _, d := range dirs {
		if d.path == "" {
			outsidePackages = false
		}
	}
	for _, p := range paths {
		if !nonCode[strings.ToLower(path.Ext(p))] {
			allNonCode = false
		}
		if !path.IsAbs(p) || within(p, c.Scope.Workdir) {
			outsideWorkdir = false
		}
		for _, d := range dirs {
			if !path.IsAbs(p) || d.recursive && within(p, d.path) || !d.recursive && path.Dir(p) == d.path {
				outsidePackages = false
			}
		}
	}
	var out []string
	if allNonCode {
		out = append(out, "non_code_path")
	}
	if outsideWorkdir {
		out = append(out, "outside_checked_workdir")
	} else if outsidePackages && len(dirs) > 0 {
		out = append(out, "outside_checked_packages")
	}
	return out
}

func (a *analysis) groups(lastReq int) []GapGroup {
	byType := map[string][]gap{}
	for _, g := range a.gaps {
		byType[g.typ] = append(byType[g.typ], g)
	}
	out := []GapGroup{}
	for _, d := range gapDescriptions {
		gaps := byType[d.Type]
		if len(gaps) == 0 {
			continue
		}
		sort.SliceStable(gaps, func(i, j int) bool { return gaps[i].at < gaps[j].at })
		group := GapGroup{Type: d.Type, Description: d.Description, Count: len(gaps)}
		for _, g := range gaps {
			item := GapItem{Detail: g.detail}
			if g.at < len(a.events) {
				item.Ref = ref(a.events[g.at])
			}
			// Only gaps from the last supported edit to the anchor are
			// highlighted, and possible changes that mark a row. Records
			// after the anchor count too.
			item.Highlighted = g.end >= lastReq || g.marks
			if item.Highlighted {
				group.HighlightedCount++
			}
			group.Items = append(group.Items, item)
		}
		out = append(out, group)
	}
	return out
}

// uniqueObject rejects duplicate top-level keys, trailing data and non-objects.
// Bound the number of fields in these small, identity-bearing payloads.
// Decoding directly into a struct would accept case-insensitive key aliases.
func uniqueObject(content string) map[string]json.RawMessage {
	d := json.NewDecoder(strings.NewReader(content))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || len(out) >= 64 || out[key] != nil || d.Decode(&value) != nil {
			return nil
		}
		out[key] = value
	}
	if _, err := d.Token(); err != nil {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return out
}

// Apply exact field spelling to the command-bearing fields. Unmarshalling
// a struct by itself would allow a later case-insensitive alias to win.
func shellArguments(input string, names ...string) bool {
	obj := uniqueObject(input)
	if obj == nil {
		return false
	}
	for key := range obj {
		for _, name := range names {
			if key != name && strings.EqualFold(key, name) {
				return false
			}
		}
	}
	return true
}

var processExitLine = regexp.MustCompile(`(?m)^(?:Process exited with code |Exit code: ?|Exit code )(-?[0-9]+)\r?$`)

// The native normalizer retains the first textual exit marker and the last
// matching JSON field. A contradictory status or live session disqualifies
// either as evidence of successful verification.
func consistentProcessEnvelope(raw string) bool {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "{") {
		object := uniqueObject(raw)
		for name := range object {
			switch name {
			case "wall_time_seconds":
				if n, err := strconv.ParseFloat(string(object[name]), 64); err != nil || n < 0 {
					return false
				}
			case "chunk_id", "output", "exit_code", "original_token_count":
			default:
				return false
			}
		}
		return string(object["exit_code"]) == "0"
	}
	matches := processExitLine.FindAllStringSubmatch(raw, 2)
	return len(matches) == 1 && matches[0][1] == "0" && !strings.Contains(raw, "Process running with session")
}

// recordedDirectory follows native evidence in source order. A turn boundary
// invalidates an earlier implicit directory even if the inventory still
// displays that directory for the entire session.
type recordedDirectory struct {
	cwd, turn string
	inTurn    bool
}

func (d *recordedDirectory) next(e *observe.Event) string {
	if e.Agent == "claude" {
		return e.RecordCWD
	}
	switch {
	case e.Kind == "session.metadata" || e.Kind == "session.context":
		d.cwd, d.turn, d.inTurn = e.RecordCWD, e.TurnID, e.Kind == "session.context"
	case e.WorkingDirectoryChanged || e.Kind == "turn.ended" || e.Kind == "turn.interrupted" || e.Kind == "context.compacted" ||
		d.turn != "" && e.TurnID != "" && d.turn != e.TurnID || e.Kind == "turn.started" && d.inTurn && (d.turn == "" || e.TurnID == ""):
		*d = recordedDirectory{}
	case e.Kind == "turn.started" || e.TurnID != "":
		d.turn, d.inTurn = e.TurnID, true
	}
	return d.cwd
}
