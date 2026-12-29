package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

var update = flag.Bool("update", false, "rewrite golden reports in testdata/verify/golden")

const fixtures = "../../testdata/verify"

// load returns the report and the fixture's line start offsets.
func load(t *testing.T, name string) (Report, []int64) {
	t.Helper()
	agent := "codex"
	data, err := os.ReadFile(filepath.Join(fixtures, name))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data[:min(len(data), 200)], []byte(`"sessionId"`)) {
		agent = "claude"
	}
	events, err := ReadSource(context.Background(), agent, filepath.Join(fixtures, name), observe.DefaultMaxRecordBytes, "local")
	if err != nil {
		t.Fatal(err)
	}
	lines := []int64{0}
	for i, b := range data {
		if b == '\n' {
			lines = append(lines, int64(i+1))
		}
	}
	return Analyze(events), lines
}

type want struct {
	rows     map[string]string // Scope label to status.
	noCheck  bool
	gaps     map[string][2]int // Gap type to {count, highlighted count}; the set of types must match.
	notes    map[string]string
	annotate map[string]string
	outcomes map[string]string // Scope label to latest/only outcome.
	anchor   string
	edits    map[string]bool   // Edit status to counted.
	relation string            // Relation of every check, when set.
	bases    map[string]string // Scope label to the latest check's outcome basis.
	ignored  int               // Records counted in ignored_record_types.
	// Scope label to unseen_change_after_latest; every listed row is checked.
	unseen map[string]bool
	// Edit tool to {outcome basis, reason}; every edit of that tool must match.
	editBases map[string][2]string
	// Gap type to {detail, "highlighted" or ""} of its first item.
	gapItem map[string][2]string
}

func label(s Scope) string {
	if s.Command != "" {
		return s.Tool + " via " + s.Command
	}
	return strings.Join(append(append([]string{s.Tool}, s.Packages...), s.Filters...), " ")
}

func TestAcceptance(t *testing.T) {
	for _, test := range []struct {
		name, file string
		want       want
	}{
		{"A1 pass then patch", "a1_pass_then_patch.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, anchor: "message.assistant"}},
		{"A2 rerun after patch", "a2_rerun_after_patch.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, notes: map[string]string{"go test ./...": "later_matching_check_recorded"}, unseen: map[string]bool{"go test ./...": false}}},
		{"A3 narrow rerun", "a3_narrow_rerun.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit, "go test ./pkg/a -run=TestX": PassingAfterLastEdit}}},
		{"A4 readme edit", "a4_readme_edit.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, annotate: map[string]string{"go test ./...": "non_code_path"}, noCheck: true, outcomes: map[string]string{"go test ./...": OutcomePass}}},
		{"A5 outside package", "a5_outside_package.jsonl", want{rows: map[string]string{"go test ./pkg/a": PassingPredatesEdit}, annotate: map[string]string{"go test ./pkg/a": "outside_checked_packages"}, noCheck: true}},
		{"A6 ambiguous", "a6_ambiguous.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous, "make via make test": OnlyAmbiguous, "go vet via bash -c 'go vet ./...'": OnlyAmbiguous}, gaps: map[string][2]int{"ambiguous_check": {6, 6}}}},
		{"A7 background", "a7_background.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous}, outcomes: map[string]string{"go test ./...": OutcomeNotResult}, gaps: map[string][2]int{"not_a_check_result": {1, 1}}}},
		{"A8 no tests", "a8_no_tests.jsonl", want{rows: map[string]string{"go test ./pkg/a -run=Nope": RanNoTests, "go test ./docs": RanNoTests}}},
		{"A9 fail then patch", "a9_fail_then_patch.jsonl", want{rows: map[string]string{"go test ./...": FailingPredatesEditNoRerun}, noCheck: true}},
		{"A14 compaction", "a14_compaction.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true}},
		{"A15 sed after pass", "a15_sed_after_pass.jsonl", want{rows: map[string]string{"go test ./...": PassingNoEditRecorded}, gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		{"A16 failed edit", "a16_failed_edit.jsonl", want{rows: map[string]string{"go test ./...": PassingNoEditRecorded}, edits: map[string]bool{"failed": false}, outcomes: map[string]string{"go test ./...": OutcomePass}}},
		{"A17 missing result", "a17_missing_result.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous}, outcomes: map[string]string{"go test ./...": OutcomeNotResult}, gaps: map[string][2]int{"not_a_check_result": {1, 1}, "partial_record": {1, 1}}}},
		{"claude basis and cached", "claude_basis_cached.jsonl", want{rows: map[string]string{"go build ./...": PassingNoEditRecorded, "go test ./...": PassingNoEditRecorded}, outcomes: map[string]string{"go build ./...": OutcomePass, "go test ./...": OutcomePassCached}}},
		{"concurrent edit and check", "concurrent_same_message.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, gaps: map[string][2]int{"concurrent_ordering": {1, 1}}, relation: "ordering_not_established"}},
		{"broader pass is context only, end of source", "broader_covers_no_reply.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit, "go test ./pkg/a -run=TestX": PassingPredatesEdit}, anchor: "end_of_source"}},
		{"nested exec and delegated agent", "nested_exec_delegated.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, gaps: map[string][2]int{"ambiguous_check": {1, 1}, "delegated_agent": {1, 1}}}},
		{"gaps before the last edit are counted, not highlighted", "gap_before_edit.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 0}, "unclassified_command": {1, 1}}}},
		{"edit with unknown outcome", "edit_unknown_outcome.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}, gaps: map[string][2]int{"edit_without_result": {1, 1}}}},
		{"failing check after the last edit", "fail_after_patch.jsonl", want{rows: map[string]string{"go test ./...": FailingLatest, "go vet ./...": PassingAfterLastEdit}, relation: "after_last_edit", outcomes: map[string]string{"go test ./...": OutcomeFail, "go vet ./...": OutcomePass}}},
		{"go flags that do not run checks", "go_flags_no_run.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit, "go build ./...": PassingPredatesEdit, "go test ./pkg/a -c": OnlyAmbiguous, "go build ./... -n": OnlyAmbiguous, "go test ./... -exec=true": OnlyAmbiguous, "go test ./... -run=TestX": PassingAfterLastEdit}, gaps: map[string][2]int{"ambiguous_check": {3, 3}}}},
		{"claude results that are not check results", "claude_not_results.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous, "go build ./...": OnlyAmbiguous, "go vet ./...": PassingAfterLastEdit}, outcomes: map[string]string{"go test ./...": OutcomeNotResult, "go build ./...": OutcomeNotResult}, gaps: map[string][2]int{"not_a_check_result": {2, 2}}}},
		{"edit without result concurrent with a check", "unpaired_edit.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}, gaps: map[string][2]int{"concurrent_ordering": {1, 1}, "edit_without_result": {1, 1}}}},
		{"notebook edit outside the checked workdir", "outside_workdir.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, annotate: map[string]string{"go test ./...": "outside_checked_workdir"}, noCheck: true}},
		{"claude tool activity after the last message", "trailing_activity_claude.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, anchor: "end_of_source"}},
		{"codex tool activity after the last message", "trailing_activity_codex.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, anchor: "end_of_source", gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		// Codex exec scripts.
		{"exec printed exit code 0", "exec_printed_exit0.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, outcomes: map[string]string{"go test ./...": OutcomePass}, bases: map[string]string{"go test ./...": "exec_printed_result"}, relation: "after_last_edit", unseen: map[string]bool{"go test ./...": false}}},
		{"exec printed exit code 1", "exec_printed_exit1.jsonl", want{rows: map[string]string{"go test ./pkg/a": FailingLatest}, outcomes: map[string]string{"go test ./pkg/a": OutcomeFail}, bases: map[string]string{"go test ./pkg/a": "exec_printed_result"}}},
		{"exec printed results by position", "exec_printed_positional.jsonl", want{rows: map[string]string{"go vet ./...": PassingAfterLastEdit, "go test ./...": FailingLatest}, outcomes: map[string]string{"go vet ./...": OutcomePass, "go test ./...": OutcomeFail}, bases: map[string]string{"go vet ./...": "exec_printed_result", "go test ./...": "exec_printed_result"}}},
		{"exec printed a running session", "exec_printed_session.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous}, outcomes: map[string]string{"go test ./...": OutcomeNotResult}, noCheck: true, gaps: map[string][2]int{"not_a_check_result": {1, 1}}}},
		{"exec printed text with a FAIL line", "exec_text_fail_line.jsonl", want{rows: map[string]string{"go test ./pkg/a": FailingLatest}, outcomes: map[string]string{"go test ./pkg/a": OutcomeFail}, bases: map[string]string{"go test ./pkg/a": "go_output_fail_line"}}},
		{"exec printed text with ok lines only", "exec_text_ok_only.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous}, outcomes: map[string]string{"go test ./...": OutcomeAmbiguous}, noCheck: true, gaps: map[string][2]int{"ambiguous_check": {1, 1}}}},
		{"literal apply_patch in exec after a pass", "exec_patch_after_pass.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}, editBases: map[string][2]string{"apply_patch in exec": {"exec_script_banner", reasonPatchCompleted}}}},
		{"dynamic apply_patch in exec after a pass", "exec_dynamic_patch.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}, gaps: map[string][2]int{"edit_in_exec_paths_unknown": {1, 1}}, editBases: map[string][2]string{"apply_patch in exec": {"exec_script_banner", reasonPatchCompleted}}}},
		{"apply_patch in exec after a no-break space", "exec_unicode_space_patch.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}}},
		{"exec result envelope not recognized", "exec_envelope_unknown.jsonl", want{rows: map[string]string{"go test ./...": OnlyAmbiguous}, outcomes: map[string]string{"go test ./...": OutcomeAmbiguous}, noCheck: true, edits: map[string]bool{"outcome_unknown": true}, gaps: map[string][2]int{"ambiguous_check": {1, 1}, "edit_without_result": {1, 1}}, gapItem: map[string][2]string{"ambiguous_check": {reasonExecEnvelope, "highlighted"}, "edit_without_result": {"apply_patch in exec: " + reasonExecEnvelope, "highlighted"}}}},
		{"shell mutator in a running exec script", "exec_running_mutator.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 1}, "unclassified_command": {1, 0}}, unseen: map[string]bool{"go test ./...": true}}},
		{"shell mutator concurrent with the check", "concurrent_mutator.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		{"shell mutator between the check and a later edit", "change_between_check_and_edit.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, gaps: map[string][2]int{"shell_edit_paths_unknown": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		{"codex working directory change", "thread_settings_cwd.jsonl", want{rows: map[string]string{"go test ./...": PassingNoEditRecorded}, gaps: map[string][2]int{"uninterpreted_record": {1, 1}}, ignored: 1}},
		{"exec loop", "exec_loop.jsonl", want{rows: map[string]string{"go test via exec script": OnlyAmbiguous}, noCheck: true, gaps: map[string][2]int{"ambiguous_check": {1, 1}, "nested_exec": {1, 1}}}},
		{"straight-line exec patch then test", "exec_straight_patch_then_test.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, edits: map[string]bool{"outcome_unknown": true}, bases: map[string]string{"go test ./...": "exec_printed_result"}, notes: map[string]string{"go test ./...": "later_matching_check_recorded"}}},
		// Claude edit results, outside changes and inert records.
		{"claude edit success via toolUseResult and a failed write", "claude_edit_tool_use_result.jsonl", want{rows: map[string]string{"go test ./...": PassingPredatesEdit}, noCheck: true, edits: map[string]bool{"tool_success": true, "failed": false}, editBases: map[string][2]string{"Edit": {"claude_tool_use_result", ""}, "Write": {"claude_is_error", ""}}}},
		{"claude edited_text_file after a pass", "claude_edited_text_file.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"external_file_change": {1, 1}}, unseen: map[string]bool{"go test ./...": true}, gapItem: map[string][2]string{"external_file_change": {"/demo/project/pkg/a/x.go", "highlighted"}}, editBases: map[string][2]string{"Edit": {"claude_tool_use_result", ""}}}},
		{"claude edited_text_file after the reply", "claude_edited_after_reply.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"external_file_change": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		{"claude hook after a pass", "claude_hook_after_pass.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, gaps: map[string][2]int{"uninterpreted_record": {1, 1}}, unseen: map[string]bool{"go test ./...": true}}},
		{"claude edits without a usable flag", "claude_edit_no_flag.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, edits: map[string]bool{"outcome_unknown": true}, editBases: map[string][2]string{"Edit": {"", ""}, "Write": {"", ""}}, unseen: map[string]bool{"go test ./...": false}}},
		{"claude edit paired across a hook", "claude_edit_hook_between.jsonl", want{rows: map[string]string{"go test ./...": PassingAfterLastEdit}, edits: map[string]bool{"tool_success": true}, editBases: map[string][2]string{"Edit": {"claude_tool_use_result", ""}}, gaps: map[string][2]int{"uninterpreted_record": {1, 1}}, unseen: map[string]bool{"go test ./...": false}}},
		{"claude inert records", "inert_records_claude.jsonl", want{rows: map[string]string{"go test ./...": PassingNoEditRecorded}, gaps: map[string][2]int{"uninterpreted_record": {1, 1}}, ignored: 5}},
		{"codex inert records", "inert_records_codex.jsonl", want{rows: map[string]string{"go test ./...": PassingNoEditRecorded}, gaps: map[string][2]int{"uninterpreted_record": {1, 1}}, ignored: 7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, _ := load(t, test.file)
			got := map[string]ScopeRow{}
			for _, row := range r.Scopes {
				got[label(row.Scope)] = row
			}
			if len(got) != len(test.want.rows) {
				t.Errorf("rows = %v, want %v", keys(got), test.want.rows)
			}
			for l, status := range test.want.rows {
				if got[l].Status != status {
					t.Errorf("%s status = %q, want %q", l, got[l].Status, status)
				}
				for _, c := range got[l].Checks {
					if c.Outcome == OutcomeAmbiguous && (c.Latest || got[l].Status != OnlyAmbiguous && c.passed()) {
						t.Errorf("%s ambiguous check treated as established", l)
					}
				}
			}
			for _, row := range r.Scopes {
				for _, c := range row.Checks {
					if test.want.relation != "" && c.Relation != test.want.relation {
						t.Errorf("relation = %s, want %s", c.Relation, test.want.relation)
					}
				}
			}
			if r.NoCheckAfterLastEdit != test.want.noCheck {
				t.Errorf("no_check_after_last_edit = %v", r.NoCheckAfterLastEdit)
			}
			for l, note := range test.want.notes {
				found := false
				for _, c := range got[l].Checks {
					found = found || contains(c.Notes, note)
				}
				if !found {
					t.Errorf("%s missing note %s: %+v", l, note, got[l].Checks)
				}
			}
			for l, a := range test.want.annotate {
				if !contains(got[l].Annotations, a) {
					t.Errorf("%s annotations = %v, want %s", l, got[l].Annotations, a)
				}
			}
			for l, o := range test.want.outcomes {
				for _, c := range got[l].Checks {
					if c.Outcome != o {
						t.Errorf("%s outcome = %s, want %s", l, c.Outcome, o)
					}
					if o == OutcomePass || o == OutcomePassCached || o == OutcomeFail {
						if c.OutcomeBasis == "" {
							t.Errorf("%s established outcome without a basis", l)
						}
						if r.Source.Agent == "claude" && c.OutcomeBasis != "claude_is_error" {
							t.Errorf("%s basis = %q", l, c.OutcomeBasis)
						}
					}
				}
			}
			groups := map[string]GapGroup{}
			for _, g := range r.Gaps {
				groups[g.Type] = g
			}
			if len(groups) != len(test.want.gaps) {
				t.Errorf("gap types = %+v, want %v", r.Gaps, test.want.gaps)
			}
			for typ, counts := range test.want.gaps {
				if g := groups[typ]; g.Count != counts[0] || g.HighlightedCount != counts[1] || len(g.Items) != g.Count {
					t.Errorf("gap %s = %+v, want count %d, %d highlighted", typ, g, counts[0], counts[1])
				}
			}
			for l, basis := range test.want.bases {
				for _, c := range got[l].Checks {
					if c.Latest && c.OutcomeBasis != basis {
						t.Errorf("%s basis = %q, want %q", l, c.OutcomeBasis, basis)
					}
				}
			}
			ignored := 0
			for _, n := range r.IgnoredRecordTypes {
				ignored += n
			}
			if ignored != test.want.ignored {
				t.Errorf("ignored records = %v, want %d", r.IgnoredRecordTypes, test.want.ignored)
			}
			if test.want.anchor != "" && r.Anchor.Kind != test.want.anchor {
				t.Errorf("anchor = %s", r.Anchor.Kind)
			}
			for status, counted := range test.want.edits {
				found := false
				for _, e := range r.Edits {
					if e.Status == status && e.Counted == counted {
						found = true
					}
				}
				if !found {
					t.Errorf("no %s edit with counted=%v: %+v", status, counted, r.Edits)
				}
			}
			for l, unseen := range test.want.unseen {
				if row, ok := got[l]; !ok || row.UnseenChangeAfter != unseen {
					t.Errorf("%s unseen_change_after_latest = %v, want %v", l, row.UnseenChangeAfter, unseen)
				}
			}
			for tool, want := range test.want.editBases {
				n := 0
				for _, e := range r.Edits {
					if e.Tool == tool {
						n++
						if e.OutcomeBasis != want[0] || e.Reason != want[1] {
							t.Errorf("%s edit basis, reason = %q, %q; want %q, %q", tool, e.OutcomeBasis, e.Reason, want[0], want[1])
						}
					}
				}
				if n == 0 {
					t.Errorf("no %s edit: %+v", tool, r.Edits)
				}
			}
			for typ, want := range test.want.gapItem {
				if g := groups[typ]; len(g.Items) == 0 || g.Items[0].Detail != want[0] || g.Items[0].Highlighted != (want[1] == "highlighted") {
					t.Errorf("gap %s first item = %+v, want %v", typ, g.Items, want)
				}
			}
		})
	}
}

// A1 cites the check request, result, edit and anchor by byte range.
func TestCitations(t *testing.T) {
	r, lines := load(t, "a1_pass_then_patch.jsonl")
	at := func(line int) [2]int64 { return [2]int64{lines[line], lines[line+1]} }
	span := func(ref Ref) [2]int64 { return [2]int64{ref.Offset, ref.EndOffset} }
	c := r.Scopes[0].Checks[0]
	if c.Result == nil || span(c.Request) != at(2) || span(*c.Result) != at(3) {
		t.Fatalf("check citations: %+v", c)
	}
	if r.LastEdit == nil || span(r.LastEdit.Request) != at(4) || r.LastEdit.Result == nil || span(*r.LastEdit.Result) != at(5) || r.LastEdit.Paths[0] != "/demo/project/pkg/a/x.go" {
		t.Fatalf("edit citation: %+v", r.LastEdit)
	}
	if span(r.Anchor.Ref) != at(6) || !strings.HasSuffix(r.Anchor.Ref.Path, "a1_pass_then_patch.jsonl") {
		t.Fatalf("anchor citation: %+v", r.Anchor)
	}
	if c.ExitCode == nil || *c.ExitCode != 0 || c.OutcomeBasis != "recorded_process_exit" {
		t.Fatalf("outcome basis: %+v", c)
	}
	r, lines = load(t, "a14_compaction.jsonl")
	if len(r.ContextCompactions) != 1 || r.ContextCompactions[0].Offset != lines[4] {
		t.Fatalf("compaction not listed: %+v", r.ContextCompactions)
	}
	r, _ = load(t, "a16_failed_edit.jsonl")
	if r.LastEdit != nil || len(r.Edits) != 1 || r.Edits[0].Result == nil {
		t.Fatalf("failed edit counted or missing: %+v", r.Edits)
	}
	// A2: the earlier check carries the note; the rerun is latest.
	r, _ = load(t, "a2_rerun_after_patch.jsonl")
	if checks := r.Scopes[0].Checks; len(checks) != 2 || !contains(checks[0].Notes, "later_matching_check_recorded") || checks[0].Latest || checks[0].Relation != "predates_last_edit" || !checks[1].Latest || checks[1].Relation != "after_last_edit" || len(checks[1].Notes) != 0 {
		t.Fatalf("A2 history: %+v", checks)
	}
	// A gap before the last edit is cited and not highlighted.
	r, lines = load(t, "gap_before_edit.jsonl")
	for _, g := range r.Gaps {
		if g.Type == "shell_edit_paths_unknown" && (g.Items[0].Ref.Offset != lines[2] || g.Items[0].Highlighted) {
			t.Fatalf("sed gap: %+v", g.Items[0])
		}
	}
	// Failing rows sort before passing ones.
	r, _ = load(t, "fail_after_patch.jsonl")
	if r.Scopes[0].Status != FailingLatest || r.NoCheckAfterLastEdit {
		t.Fatalf("failing row order: %+v", r.Scopes)
	}
	// Tool activity after the last assistant message moves the anchor to the
	// end of the source and keeps the message's citation.
	r, lines = load(t, "trailing_activity_codex.jsonl")
	if r.Anchor.Message == nil || r.Anchor.Message.Offset != lines[4] || r.Anchor.Ref.Offset != lines[len(lines)-1] || r.LastEdit == nil || r.LastEdit.Request.Offset != lines[5] {
		t.Fatalf("trailing activity: anchor=%+v last_edit=%+v", r.Anchor, r.LastEdit)
	}
	r, lines = load(t, "trailing_activity_claude.jsonl")
	if r.Anchor.Kind != "end_of_source" || r.LastEdit == nil || r.LastEdit.Request.Offset != lines[3] || r.LastEdit.Status != "tool_success" {
		t.Fatalf("edit in the last message record: anchor=%+v last_edit=%+v", r.Anchor, r.LastEdit)
	}
}

func TestEditUnknownOutcomeText(t *testing.T) {
	r, _ := load(t, "edit_unknown_outcome.jsonl")
	var text bytes.Buffer
	if err := WriteText(&text, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "possible edit, outcome unknown") {
		t.Fatalf("unknown edit not labelled:\n%s", text.String())
	}
}

func TestGoldenReports(t *testing.T) {
	abs, err := filepath.Abs(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	// Pin representative JSON and text contracts. TestAcceptance checks each
	// individual fixture's semantics independently of these output examples.
	for _, name := range []string{"a1_pass_then_patch.jsonl", "claude_edit_tool_use_result.jsonl", "exec_straight_patch_then_test.jsonl"} {
		r, _ := load(t, name)
		var text bytes.Buffer
		if err := WriteText(&text, r); err != nil {
			t.Fatal(err)
		}
		// Reports cite the absolute source path, as the CLI prints it. Goldens
		// store it relative to the repository so they do not depend on the
		// checkout location; the absolute form is asserted here first.
		header, _, _ := strings.Cut(text.String(), "\n")
		if want := strconv.QuoteToASCII(filepath.Join(abs, name)); !strings.HasSuffix(header, want) || r.Source.Path != filepath.Join(abs, name) {
			t.Fatalf("%s: header %q does not cite the absolute path %s", name, header, want)
		}
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		base := strings.TrimSuffix(name, ".jsonl")
		for ext, got := range map[string][]byte{".json": append(data, '\n'), ".txt": text.Bytes()} {
			got = bytes.ReplaceAll(got, []byte(abs+"/"), []byte("testdata/verify/"))
			golden := filepath.Join(fixtures, "golden", base+ext)
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			expected, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/verify -update)", err)
			}
			if !bytes.Equal(got, expected) {
				t.Errorf("%s differs from golden; run go test ./internal/verify -update and review the diff\n%s", golden, got)
			}
		}
	}
}

// A19: no output string claims the task is verified, correct, done or fixed.
var claim = regexp.MustCompile(`(?i)\b(verified|verifies|correct|correctly|done|fixed)\b`)

func TestNoTaskClaims(t *testing.T) {
	entries, err := os.ReadDir(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		r, _ := load(t, entry.Name())
		var text bytes.Buffer
		if err := WriteText(&text, r); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(r)
		all = append(all, text.String(), string(data))
	}
	all = append(all, Question)
	all = append(all, limits...)
	for _, d := range gapDescriptions {
		all = append(all, d.Description)
	}
	for _, l := range statusLabels {
		all = append(all, l)
	}
	all = append(all, execReasons...)
	for _, s := range all {
		if m := claim.FindString(s); m != "" {
			t.Fatalf("output claims %q: %s", m, s)
		}
	}
}

func TestShellClassification(t *testing.T) {
	for _, test := range []struct {
		cmd      string
		check    bool
		strict   bool
		mutator  bool
		unknown  bool
		workdir  string
		packages string
	}{
		{cmd: "go test ./...", check: true, strict: true, workdir: "/w", packages: "./..."},
		{cmd: "cd pkg/a && go test .", check: true, strict: true, workdir: "/w/pkg/a", packages: "."},
		{cmd: "GOCACHE=$TMPDIR/x CGO_ENABLED=0 go test ./pkg/a/ 2>&1", check: true, strict: true, workdir: "/w", packages: "./pkg/a"},
		{cmd: "go test -timeout 30s -run TestX ./pkg/a", check: true, strict: true, workdir: "/w", packages: "./pkg/a"},
		{cmd: "go test", check: true, strict: true, workdir: "/w", packages: "."},
		{cmd: "go test ./... > out.txt", check: true, mutator: true},
		{cmd: "go test ./... &", check: true},
		{cmd: "go test $(go list ./...)", check: true},
		{cmd: "go test `go list ./...`", check: true},
		{cmd: "cd a && cd b && go test ./...", check: true},
		{cmd: "timeout 60 go test ./...", check: true},
		{cmd: "env GOFLAGS=-count=1 go test ./...", check: true},
		{cmd: "sh -c \"go build ./...\"", check: true},
		{cmd: "go test ./... -args -v", check: true},
		{cmd: "./scripts/ci.sh", check: true},
		{cmd: "npm test", check: true, strict: true, workdir: "/w", packages: "test"},
		{cmd: "sed -i 's/a/b/' x.go && go test ./...", check: true, mutator: true},
		{cmd: "git status && git diff --stat | head -20"},
		{cmd: "sed -n '1,20p' x.go"},
		{cmd: "find . -name '*.go'"},
		{cmd: "echo hello"},
		{cmd: "rg -n Test ./pkg 2>/dev/null"},
		{cmd: "echo x > y.go", mutator: true},
		{cmd: "echo x >> y.go", mutator: true},
		{cmd: "cat a | tee b", mutator: true},
		{cmd: "perl -pi -e 's/a/b/' x.go", mutator: true},
		{cmd: "gofmt -w .", mutator: true},
		{cmd: "go generate ./...", mutator: true},
		{cmd: "go mod tidy", mutator: true},
		{cmd: "git checkout -- x.go", mutator: true},
		{cmd: "find . -name x -delete", mutator: true},
		{cmd: "find . -exec touch {} ;", unknown: true},
		{cmd: "python3 tool.py", unknown: true},
		{cmd: "cat <<EOF > x.go", unknown: true},
		{cmd: "echo 'unterminated", unknown: true},
		{cmd: "cargo test", check: true, strict: true, workdir: "/w", packages: "."},
		{cmd: "go test ./...\n", check: true, strict: true, workdir: "/w", packages: "./..."},
		{cmd: "\ncd pkg/a &&\n  go test .\n\n", check: true, strict: true, workdir: "/w/pkg/a", packages: "."},
		{cmd: "go test ./...\ngo vet ./...", check: true, unknown: true},
		{cmd: "go test -json ./...", check: true, strict: true, workdir: "/w", packages: "./..."},
		{cmd: "go test -test.run=TestX -test.v ./pkg/a", check: true, strict: true, workdir: "/w", packages: "./pkg/a"},
		{cmd: "GOFLAGS=-count=1 go test ./...", check: true, strict: true, workdir: "/w", packages: "./..."},
		{cmd: "go test -c ./pkg/a", check: true},
		{cmd: "go test -n ./...", check: true},
		{cmd: "go build -n ./...", check: true},
		{cmd: "go vet -n ./...", check: true},
		{cmd: "go test -exec=true ./...", check: true},
		{cmd: "go test -toolexec x ./...", check: true},
		{cmd: "go vet -vettool=/x ./...", check: true},
		{cmd: "go vet -json ./...", check: true},
		{cmd: "go test -unknownflag ./...", check: true},
		{cmd: "GOFLAGS=-exec=true go test ./...", check: true},
		{cmd: "sed -n 's/old/new/w pkg/a/x.go' pkg/a/x.go", unknown: true},
		{cmd: "sed -n '1w out' x.go", unknown: true},
		{cmd: "sed -n -e 1,5p -e '$p' x.go"},
		{cmd: "sed -n '/func /p' x.go"},
		{cmd: "sed 's/a/b/' x.go", unknown: true},
		{cmd: "git diff --output=x.patch", unknown: true},
		{cmd: "git log --output x.txt", unknown: true},
		{cmd: "rg --pre cat Test .", unknown: true},
		{cmd: "rg --pre-glob '*.gz' Test .", unknown: true},
	} {
		c := classify(test.cmd, "/w")
		if c.check != test.check || c.strict != test.strict || (c.mutator != "") != test.mutator || (c.unknown != "") != test.unknown {
			t.Errorf("%q: %+v", test.cmd, c)
			continue
		}
		if test.workdir != "" && (c.scope.Workdir != test.workdir || strings.Join(c.scope.Packages, " ") != test.packages) {
			t.Errorf("%q scope: %+v", test.cmd, c.scope)
		}
		if c.readOnly != (!test.check && !test.mutator && !test.unknown) {
			t.Errorf("%q read-only = %v", test.cmd, c.readOnly)
		}
	}
	// Normalized filters keep flag spellings from matching a plain run.
	for cmd, want := range map[string]string{
		"go test -test.run=TestX -test.short -test.count=1 ./...": "-count=1 -run=TestX -short",
		"GOFLAGS=-run=TestX go test ./...":                        "-run=TestX",
		"go test -c ./pkg/a":                                      "-c",
	} {
		c := classify(cmd, "/w")
		if got := strings.Join(c.scope.Filters, " "); got != want || !c.scope.Narrow() {
			t.Errorf("%q filters = %q narrow=%v, want %q", cmd, got, c.scope.Narrow(), want)
		}
	}
	if c := classify("go test -json ./...", "/w"); !c.jsonOutput || c.scope.Narrow() {
		t.Errorf("go test -json: %+v", c)
	}
}

func TestScopeCoverage(t *testing.T) {
	broad := Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./..."}}
	for _, test := range []struct {
		narrow Scope
		covers bool
	}{
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg/a"}, Filters: []string{"-run=TestX"}}, true},
		{Scope{Tool: "go test", Workdir: "/w/pkg", Packages: []string{"."}}, true},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg/a"}, Filters: []string{"-tags=integration"}}, false},
		{Scope{Tool: "go vet", Workdir: "/w", Packages: []string{"./pkg/a"}}, false},
		{Scope{Tool: "go test", Workdir: "/other", Packages: []string{"."}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"../x"}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"example.com/x"}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg"}, Env: []string{"GOOS=windows"}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg"}, Filters: []string{"-c"}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./..."}, Filters: []string{"-exec=true"}}, false},
		{Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg"}, Filters: []string{"-short", "-count=1"}}, true},
	} {
		if got := broad.covers(test.narrow); got != test.covers {
			t.Errorf("covers(%+v) = %v", test.narrow, got)
		}
	}
	// A narrower check never resolves a broader one.
	if (Scope{Tool: "go test", Workdir: "/w", Packages: []string{"./pkg/a"}}).covers(broad) {
		t.Fatal("narrow scope covered broad scope")
	}
}

func TestGoTestOutput(t *testing.T) {
	for text, want := range map[string]string{
		"ok  \tx/a\t0.1s\n?   \tx/b\t[no test files]\n": OutcomePass,
		"?   \tx/b\t[no test files]\n":                  OutcomeRanNoTests,
		"ok  \tx/a\t0.1s [no tests to run]\n":           OutcomeRanNoTests,
		"ok  \tx/a\t(cached)\n":                         OutcomePassCached,
		"":                                              OutcomeNotResult,
		"Command timed out after 2m 0.0s":               OutcomeNotResult,
		"PASS\n":                                        OutcomeNotResult,
		"Exit code: 0\nOutput:\nok  \tx/a\t(cached) coverage: 1%": OutcomePassCached,
	} {
		if got, _ := goTestOutcome(text); got != want {
			t.Errorf("%q = %s, want %s", text, got, want)
		}
	}
	// go test -json: package lines are read from the Output fields.
	for text, want := range map[string]string{
		`{"Action":"output","Package":"x/a","Output":"ok  \tx/a\t0.1s\n"}` + "\n" + `{"Action":"pass","Package":"x/a"}` + "\n" + `{"Action":"output","Package":"x/b","Output":"?   \tx/b\t[no test files]\n"}` + "\n": OutcomePass,
		`{"Action":"output","Package":"x/b","Output":"?   \tx/b\t[no test files]\n"}` + "\n" + `{"Action":"skip","Package":"x/b"}`:                                                                                    OutcomeRanNoTests,
		`{"Action":"output","Package":"x/a","Output":"ok  \tx/a\t(cached)\n"}`:                                                                                                                                        OutcomePassCached,
		`{"Action":"start","Package":"x/a"}`: OutcomeNotResult,
	} {
		if got, _ := goTestOutcome(goTestJSONText(text)); got != want {
			t.Errorf("-json %q = %s, want %s", text, got, want)
		}
	}
}

func TestPatchPaths(t *testing.T) {
	patch := "*** Begin Patch\r\n*** Add File: pkg/new.go\r\n+x\r\n*** Update File: pkg/a/x.go\r\n*** Move to: pkg/b/x.go\r\n@@\r\n*** Delete File: /abs/old.go\r\n*** End Patch\r\n"
	want := "/w/pkg/new.go /w/pkg/a/x.go /w/pkg/b/x.go /abs/old.go"
	envelope, _ := json.Marshal(map[string]string{"input": patch})
	for name, content := range map[string]string{"raw": patch, "json input": string(envelope)} {
		if got := strings.Join(patchPaths(content, "/w"), " "); got != want {
			t.Errorf("%s: paths = %q, want %q", name, got, want)
		}
	}
	if got := patchPaths("*** Update File: x.go\n", ""); len(got) != 1 || got[0] != "x.go" {
		t.Errorf("no workdir: %q", got)
	}
}

func keys(m map[string]ScopeRow) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func contains(values []string, v string) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

// Analyze is a pure function over normalized events; these cases need no file.
func TestAnalyzeEvents(t *testing.T) {
	src := func(gen, off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: gen, Offset: off, EndOffset: off + 10}
	}
	flag := func(v bool) *bool { return &v }
	bash := func(id string, off int64, cmd string) observe.Event {
		return observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", ToolCallID: id, Source: src(1, off), Content: `{"command":"` + cmd + `"}`, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	result := func(req observe.Event, off int64, isError *bool, content string) observe.Event {
		r := req
		return observe.Event{Agent: "claude", Kind: "tool.result", ToolName: req.ToolName, ToolCallID: req.ToolCallID, Source: src(req.Source.Generation, off), IsError: isError, Content: content, ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &r}}
	}
	reply := observe.Event{Agent: "claude", Kind: "message.assistant", Source: src(1, 900)}

	fail := bash("a", 10, "go test ./...")
	r := Analyze([]observe.Event{fail, result(fail, 20, flag(true), "FAIL"), reply})
	if c := r.Scopes[0]; c.Status != FailingLatest || c.Checks[0].OutcomeBasis != "claude_is_error" {
		t.Fatalf("claude failure: %+v", c)
	}

	interrupted := bash("b", 10, "go test ./...")
	r = Analyze([]observe.Event{interrupted, result(interrupted, 20, flag(true), "[Request interrupted by user for tool use]"), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeNotResult {
		t.Fatalf("interruption counted as a result: %+v", c)
	}

	unflagged := bash("c", 10, "go test ./...")
	r = Analyze([]observe.Event{unflagged, result(unflagged, 20, nil, "ok  \tx\t0.1s"), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeNotResult {
		t.Fatalf("missing is_error flag counted as a pass: %+v", c)
	}

	// Events arrive out of order; generations order before offsets.
	pass := bash("d", 10, "go test ./...")
	later := observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", ToolCallID: "e", Source: src(2, 5), Content: `{"command":"ls"}`, ContentCaptured: true}
	hidden := observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", ToolCallID: "f", Source: src(2, 6)}
	lastReply := observe.Event{Agent: "claude", Kind: "message.assistant", Source: src(2, 50)}
	r = Analyze([]observe.Event{lastReply, hidden, later, result(pass, 20, flag(false), "ok  \tx\t0.1s"), pass})
	types := map[string]bool{}
	for _, g := range r.Gaps {
		types[g.Type] = true
	}
	if r.Anchor.Ref.Generation != 2 || r.Scopes[0].Status != PassingNoEditRecorded || !types["source_generation_change"] || !types["metadata_only_input"] || types["unclassified_command"] {
		t.Fatalf("ordering or gaps: anchor=%+v scopes=%+v gaps=%+v", r.Anchor, r.Scopes, r.Gaps)
	}

	if r := Analyze(nil); r.Anchor.Kind != "end_of_source" || r.Scopes == nil || r.Gaps == nil || r.Edits == nil || len(r.Limits) == 0 {
		t.Fatalf("empty report: %+v", r)
	}
	if r := Analyze(nil).WithSource("/s.jsonl", "codex"); r.Source.Path != "/s.jsonl" || r.Source.Agent != "codex" || r.Anchor.Ref.Path != "/s.jsonl" {
		t.Fatalf("source identity for an empty source: %+v", r)
	}

	// Every supported Claude edit tool makes an earlier pass out of date.
	edit := func(id string, off int64, tool, input string) observe.Event {
		return observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: tool, ToolCallID: id, Source: src(1, off), Content: input, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	for _, test := range []struct{ tool, input, path string }{
		{"Write", `{"file_path":"/w/a.go","content":"x"}`, "/w/a.go"},
		{"MultiEdit", `{"file_path":"b.go","edits":[]}`, "/w/b.go"},
		{"NotebookEdit", `{"notebook_path":"/w/n.ipynb","new_source":"x"}`, "/w/n.ipynb"},
	} {
		pass := bash("p", 10, "go test ./...")
		e := edit("e", 30, test.tool, test.input)
		r := Analyze([]observe.Event{pass, result(pass, 20, flag(false), "ok  \tx\t0.1s"), e, result(e, 40, flag(false), "ok"), reply})
		if len(r.Edits) != 1 || r.Edits[0].Tool != test.tool || strings.Join(r.Edits[0].Paths, " ") != test.path || !r.Edits[0].Counted || r.Scopes[0].Status != PassingPredatesEdit {
			t.Errorf("%s: edits=%+v scopes=%+v", test.tool, r.Edits, r.Scopes)
		}
	}

	// A Claude edit result without an is_error flag is a possible edit.
	pass = bash("p", 10, "go test ./...")
	e := edit("e", 30, "Edit", `{"file_path":"/w/a.go"}`)
	r = Analyze([]observe.Event{pass, result(pass, 20, flag(false), "ok  \tx\t0.1s"), e, result(e, 40, nil, "ok"), reply})
	if len(r.Edits) != 1 || r.Edits[0].Status != "outcome_unknown" || !r.Edits[0].Counted || r.Scopes[0].Status != PassingPredatesEdit {
		t.Fatalf("unflagged edit result: %+v", r.Edits)
	}

	// An invalid record is an uninterpreted_record gap citing its offset.
	invalid := observe.Event{Agent: "claude", Kind: "record.invalid", Source: src(1, 15)}
	r = Analyze([]observe.Event{invalid, reply})
	if len(r.Gaps) != 1 || r.Gaps[0].Type != "uninterpreted_record" || r.Gaps[0].Items[0].Ref.Offset != 15 {
		t.Fatalf("invalid record gap: %+v", r.Gaps)
	}

	// An ambiguous check overlapping an edit has no established order and is
	// reported as ambiguous only: concurrent_ordering needs an established outcome.
	e = edit("e", 30, "Edit", `{"file_path":"/w/a.go"}`)
	piped := bash("q", 30, "go test ./... | tail -5")
	r = Analyze([]observe.Event{e, piped, result(e, 40, flag(false), "ok"), result(piped, 40, flag(false), "ok  \tx\t0.1s"), reply})
	types = map[string]bool{}
	for _, g := range r.Gaps {
		types[g.Type] = true
	}
	if c := r.Scopes[0].Checks[0]; c.Relation != "ordering_not_established" || !types["ambiguous_check"] || types["concurrent_ordering"] {
		t.Fatalf("ambiguous overlap: check=%+v gaps=%+v", c, r.Gaps)
	}
}

func FuzzClassify(f *testing.F) {
	for _, seed := range []string{"go test ./...", "cd a && go test -run X ./b 2>&1 | tail", "echo 'x", "a 2>&", "x >", "\\", "$(go test)", "make test", "sed -i '' x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		c := classify(cmd, "/w")
		if c.strict && (!c.check || c.reason != "") {
			t.Fatalf("strict without a clean check: %+v", c)
		}
	})
}

// Every allowlisted record type is counted and never a gap; records that can
// carry a command or outside work stay gaps.
func TestInertRecordTypes(t *testing.T) {
	src := observe.Source{Path: "/s.jsonl", Generation: 1, Offset: 10, EndOffset: 20}
	reply := observe.Event{Agent: "claude", Kind: "message.assistant", Source: observe.Source{Path: "/s.jsonl", Generation: 1, Offset: 900, EndOffset: 910}}
	record := func(key string) observe.Event {
		e := observe.Event{Agent: "claude", Kind: "record.unsupported", NativeType: key, Source: src}
		switch sub, ok := strings.CutPrefix(key, "attachment:"); {
		case ok:
			e.NativeType, e.NativeSubtype = "attachment", sub
		case strings.Contains(key, ":") || key == "world_state":
			e.Agent = "codex"
		}
		return e
	}
	for key := range inertRecordTypes {
		r := Analyze([]observe.Event{record(key), reply})
		if r.IgnoredRecordTypes[key] != 1 || len(r.Gaps) != 0 {
			t.Errorf("%s: ignored=%v gaps=%+v", key, r.IgnoredRecordTypes, r.Gaps)
		}
	}
	for key, want := range map[string]string{
		"attachment:hook_success": "uninterpreted_record", "attachment:hook_cancelled": "uninterpreted_record", "attachment:hook_additional_context": "uninterpreted_record",
		"attachment:queued_command": "uninterpreted_record", "attachment:task_status": "uninterpreted_record", "attachment:plugin_note": "uninterpreted_record",
		"attachment:remote_session_change": "uninterpreted_record", "attachment:edited_text_file": "external_file_change",
	} {
		r := Analyze([]observe.Event{record(key), reply})
		if len(r.IgnoredRecordTypes) != 0 || len(r.Gaps) != 1 || r.Gaps[0].Type != want || r.Gaps[0].Count != 1 {
			t.Errorf("%s: ignored=%v gaps=%+v", key, r.IgnoredRecordTypes, r.Gaps)
		}
	}
}
