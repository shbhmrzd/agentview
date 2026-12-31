package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/policy"
	"github.com/shbhmrzd/agentview/internal/verify"
	"github.com/shbhmrzd/agentview/internal/workspace"
)

const reviewUsage = "agentview review [--repo DIR] [--base REF] [--agent claude|codex] [--session ID] [--latest] [--dir ROOT] [--policy-paths] [--include-content] [--json] [--require-clean]"

const reviewHelp = `Usage: ` + reviewUsage + `

Unified pre-PR and handoff review for a local checkout. Composes:
  1. Git worktree state (conflicts, uncommitted edits, dirty siblings)
  2. Policy & test-rule drift against the local base ref (workflows, build/test configs)
  3. Session verification & delegated worker handoffs (requires --include-content)

Options:
  --repo DIR          Repository directory to review (default: current directory)
  --base REF          Full local base ref (refs/heads/... or refs/remotes/...)
  --agent PROVIDER    Restrict session discovery to claude or codex
  --session ID        Analyze a specific session ID for this checkout
  --latest            Pick the most recently modified matching session when multiple exist
  --dir ROOT          Custom session directory (requires --agent)
  --policy-paths      Show relative policy paths without enabling transcript analysis
  --include-content   Inspect transcript checks/edits and show policy file paths
  --json              Print versioned JSON report
  --require-clean     Exit 3 when verdict is hold or check
  --help              Show this help

Policy checks include local files that Git may ignore. AgentView never
modifies Git, executes tests, or uploads transcripts.
`

type reviewOptions struct {
	repo, base, agent, session, dir string
	latest, content, asJSON, strict bool
	policyPaths                     bool
	maxRecord                       int
}

func (o *reviewOptions) parse(args []string) error {
	f := flag.NewFlagSet("review", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.repo, "repo", "", "repository directory")
	f.StringVar(&o.base, "base", "", "local base ref")
	f.StringVar(&o.agent, "agent", "", "claude or codex")
	f.StringVar(&o.session, "session", "", "exact session ID")
	f.StringVar(&o.dir, "dir", "", "custom session root")
	f.BoolVar(&o.latest, "latest", false, "select newest matching session")
	f.BoolVar(&o.policyPaths, "policy-paths", false, "show relative policy paths")
	f.BoolVar(&o.content, "include-content", false, "read transcript content and reveal policy paths")
	f.BoolVar(&o.asJSON, "json", false, "structured JSON output")
	f.BoolVar(&o.strict, "require-clean", false, "exit 3 on findings or gaps")
	f.IntVar(&o.maxRecord, "max-record-bytes", observe.DefaultMaxRecordBytes, "max record bytes")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if o.agent != "" && o.agent != "claude" && o.agent != "codex" {
		return errors.New("review supports --agent claude or codex")
	}
	if o.dir != "" && o.agent == "" {
		return errors.New("--dir requires --agent claude or codex")
	}
	if (o.session != "" || o.latest) && !o.content {
		return errors.New("--session and --latest require --include-content")
	}
	if o.maxRecord < 1 || o.maxRecord > observe.MaxRecordBytes {
		return fmt.Errorf("max record bytes must be between 1 and %d", observe.MaxRecordBytes)
	}
	return nil
}

type reviewFinding struct {
	Severity string `json:"severity"` // hold, warn
	Category string `json:"category"` // git, policy, verify, delegation
	Code     string `json:"code"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
}

type reviewWorkspace struct {
	Branch           string   `json:"branch,omitempty"`
	BaseRef          string   `json:"base_ref,omitempty"`
	BaseOID          string   `json:"base_oid,omitempty"`
	TotalWorktrees   int      `json:"total_worktrees"`
	ActionableOthers int      `json:"actionable_siblings"`
	State            string   `json:"state"`
	Staged           int      `json:"staged,omitempty"`
	Unstaged         int      `json:"unstaged,omitempty"`
	Untracked        int      `json:"untracked_entries,omitempty"`
	Conflicts        int      `json:"conflicts,omitempty"`
	Ahead            *int     `json:"ahead,omitempty"`
	Behind           *int     `json:"behind,omitempty"`
	Coverage         string   `json:"coverage"`
	Gaps             []string `json:"gaps,omitempty"`
}

type reviewPolicy struct {
	Status         string          `json:"status"` // unchanged, changed, no_policy_files, unavailable
	BaselineFiles  int             `json:"baseline_files"`
	CandidateFiles int             `json:"candidate_files"`
	Changes        []policy.Change `json:"changes,omitempty"`
	Reason         string          `json:"reason,omitempty"`
}

type reviewVerification struct {
	Status             string         `json:"status"` // analyzed, content_disabled, no_session, ambiguous_sessions, error
	Agent              string         `json:"agent,omitempty"`
	CLIVersion         string         `json:"cli_version,omitempty"`
	CodexLineageHidden bool           `json:"codex_lineage_hidden,omitempty"`
	SessionID          string         `json:"session_id,omitempty"`
	Candidates         []verifyChoice `json:"candidates,omitempty"`
	TotalChecks        int            `json:"total_checks,omitempty"`
	PassingAfterEdit   int            `json:"passing_after_edit,omitempty"`
	StaleChecks        int            `json:"stale_checks,omitempty"`
	FailingChecks      int            `json:"failing_checks,omitempty"`
	ScopeTransitions   int            `json:"scope_transitions,omitempty"`
	DelegationsTotal   int            `json:"delegations_total,omitempty"`
	DelegationsOpen    int            `json:"delegations_unresolved,omitempty"`
	Summary            *verifySummary `json:"summary,omitempty"`
	Reason             string         `json:"reason,omitempty"`
}

type reviewReport struct {
	SchemaVersion int                `json:"schema_version"`
	Kind          string             `json:"kind"`
	ObservedAt    time.Time          `json:"observed_at"`
	Verdict       string             `json:"verdict"` // hold, check, clean
	Findings      []reviewFinding    `json:"findings"`
	Workspace     reviewWorkspace    `json:"workspace"`
	Policy        reviewPolicy       `json:"policy"`
	Verification  reviewVerification `json:"verification"`
	CoverageGaps  []string           `json:"coverage_gaps"`
	Next          string             `json:"next"`
	Limits        []string           `json:"limits"`
}

func runReview(ctx context.Context, args []string, out, errOut io.Writer) int {
	var opts reviewOptions
	if err := opts.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(out, reviewHelp)
			return 0
		}
		fmt.Fprintln(errOut, "review:", err)
		fmt.Fprintln(errOut, reviewUsage)
		return 2
	}
	report, code, err := buildReview(ctx, opts)
	if err != nil {
		fmt.Fprintln(errOut, "review:", err)
		return code
	}
	var buf bytes.Buffer
	if opts.asJSON {
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintln(errOut, "review: cannot encode JSON report")
			return 1
		}
	} else {
		renderReviewText(&buf, report)
	}
	if _, err := out.Write(buf.Bytes()); err != nil {
		fmt.Fprintln(errOut, "review: write failed")
		return 1
	}
	if opts.strict && report.Verdict != "clean" {
		return 3
	}
	return 0
}

func buildReview(ctx context.Context, opts reviewOptions) (reviewReport, int, error) {
	wsReport, err := workspace.Scan(ctx, workspace.Options{
		Dir:          opts.repo,
		Base:         opts.base,
		IncludePaths: true,
	})
	if err != nil {
		if errors.Is(err, workspace.ErrInvalidBase) {
			return reviewReport{}, 2, errors.New("--base must name an existing local branch or remote-tracking ref")
		}
		return reviewReport{}, 1, err
	}

	r := reviewReport{
		SchemaVersion: 1,
		Kind:          "unified_review",
		ObservedAt:    time.Now().UTC(),
		Findings:      []reviewFinding{},
		CoverageGaps:  []string{},
		Limits: []string{
			"Local, read-only evidence only. AgentView never runs tests, mutates Git, or establishes overall task correctness.",
			"Policy comparison checks recognized files in the local checkout, including untracked or ignored files, against the local base ref without executing scripts.",
		},
	}

	var checkoutDir string
	var currentWT *workspace.Worktree
	conflictSiblings := 0
	dirtySiblings := 0
	wsGaps := map[string]bool{}
	for i := range wsReport.Worktrees {
		wt := &wsReport.Worktrees[i]
		for _, g := range wt.Gaps {
			wsGaps[g] = true
		}
		if wt.Current {
			currentWT = wt
			if wt.Path != nil {
				checkoutDir = *wt.Path
			}
			continue
		}
		if wt.Action != "none" {
			r.Workspace.ActionableOthers++
		}
		if wt.Changes != nil && wt.Changes.Conflicts > 0 {
			conflictSiblings++
		} else if wt.State == "changed" {
			dirtySiblings++
		}
	}

	r.Workspace.TotalWorktrees = wsReport.Total
	r.Workspace.Coverage = wsReport.Coverage
	if wsReport.Base.Ref != nil {
		r.Workspace.BaseRef = *wsReport.Base.Ref
	}
	if wsReport.Base.OID != nil {
		r.Workspace.BaseOID = *wsReport.Base.OID
	}
	for g := range wsGaps {
		r.Workspace.Gaps = append(r.Workspace.Gaps, g)
	}
	slices.Sort(r.Workspace.Gaps)
	if len(r.Workspace.Gaps) > 0 {
		r.CoverageGaps = append(r.CoverageGaps, "workspace: "+strings.Join(r.Workspace.Gaps, ", "))
	}

	if currentWT != nil {
		r.Workspace.State = currentWT.State
		if currentWT.Branch != nil {
			r.Workspace.Branch = *currentWT.Branch
		} else if currentWT.Head == "detached" && currentWT.OID != nil {
			r.Workspace.Branch = "detached@" + shortStatusOID(*currentWT.OID)
		}
		r.Workspace.Ahead = currentWT.Ahead
		r.Workspace.Behind = currentWT.Behind
		if currentWT.Changes != nil {
			r.Workspace.Staged = currentWT.Changes.Staged
			r.Workspace.Unstaged = currentWT.Changes.Unstaged
			r.Workspace.Untracked = currentWT.Changes.UntrackedEntries
			r.Workspace.Conflicts = currentWT.Changes.Conflicts
		}
	}

	// 1. Git findings
	if r.Workspace.Conflicts > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "hold",
			Category: "git",
			Code:     "unresolved_conflicts",
			Summary:  fmt.Sprintf("%s in current checkout", statusCount(r.Workspace.Conflicts, "unresolved Git conflict", "unresolved Git conflicts")),
		})
	}
	if conflictSiblings > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "hold",
			Category: "git",
			Code:     "sibling_conflicts",
			Summary:  fmt.Sprintf("%s with unresolved conflicts", statusCount(conflictSiblings, "sibling worktree", "sibling worktrees")),
		})
	}

	// 2. Policy / CI / test-rule drift against local base ref
	r.Policy = evaluatePolicyDrift(ctx, checkoutDir, r.Workspace.BaseOID, opts.content || opts.policyPaths)
	switch r.Policy.Status {
	case "changed":
		for _, ch := range r.Policy.Changes {
			detail := ch.Kind + " " + ch.Action
			if ch.Path != "" {
				detail = fmt.Sprintf("%q (%s)", ch.Path, ch.Action)
			}
			if len(ch.Signals) > 0 {
				pretty := make([]string, len(ch.Signals))
				for i, s := range ch.Signals {
					pretty[i] = strings.ReplaceAll(s, "_", " ")
				}
				detail += ": " + strings.Join(pretty, ", ")
			}
			r.Findings = append(r.Findings, reviewFinding{
				Severity: "hold",
				Category: "policy",
				Code:     "policy_changed",
				Summary:  "Policy/test definition changed vs base · " + detail,
			})
		}
	case "unavailable":
		if r.Policy.Reason != "" {
			r.CoverageGaps = append(r.CoverageGaps, "policy: "+r.Policy.Reason)
		}
	}

	// 3. Session verification & delegations
	r.Verification = evaluateSessionVerification(ctx, checkoutDir, opts)
	switch r.Verification.Status {
	case "analyzed":
		addVerificationFindings(&r)
	case "content_disabled":
		if r.Verification.Reason != "" {
			r.CoverageGaps = append(r.CoverageGaps, "verification: "+r.Verification.Reason)
		}
		if len(r.Verification.Candidates) > 0 {
			r.CoverageGaps = append(r.CoverageGaps, fmt.Sprintf("verification: %s found — rerun with --include-content to check tests & delegations", statusCount(len(r.Verification.Candidates), "matching session", "matching sessions")))
		} else {
			r.CoverageGaps = append(r.CoverageGaps, "verification: transcript analysis disabled (no matching sessions discovered)")
		}
	case "ambiguous_sessions":
		r.CoverageGaps = append(r.CoverageGaps, fmt.Sprintf("verification: %d matching sessions — pass --latest or --agent <provider> --session <id>", len(r.Verification.Candidates)))
	case "no_session":
		r.CoverageGaps = append(r.CoverageGaps, "verification: no local Claude or Codex session matched this checkout directory")
	case "error":
		r.CoverageGaps = append(r.CoverageGaps, "verification: "+r.Verification.Reason)
	}

	// Lower-priority workspace warnings (dirty changes / sibling worktrees)
	if r.Workspace.Staged+r.Workspace.Unstaged+r.Workspace.Untracked > 0 {
		parts := []string{}
		if r.Workspace.Staged > 0 {
			parts = append(parts, fmt.Sprintf("%d staged", r.Workspace.Staged))
		}
		if r.Workspace.Unstaged > 0 {
			parts = append(parts, fmt.Sprintf("%d unstaged", r.Workspace.Unstaged))
		}
		if r.Workspace.Untracked > 0 {
			parts = append(parts, statusCount(r.Workspace.Untracked, "untracked entry", "untracked entries"))
		}
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "git",
			Code:     "uncommitted_changes",
			Summary:  "Uncommitted changes in current checkout · " + strings.Join(parts, ", "),
		})
	}
	if dirtySiblings > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "git",
			Code:     "dirty_sibling_worktrees",
			Summary:  fmt.Sprintf("%s with uncommitted changes (run agentview status --all)", statusCount(dirtySiblings, "sibling worktree", "sibling worktrees")),
		})
	}

	// Rank findings: hold before warn, preserving discovery priority within each tier.
	slices.SortStableFunc(r.Findings, func(a, b reviewFinding) int {
		rank := func(sev string) int {
			if sev == "hold" {
				return 0
			}
			return 1
		}
		return rank(a.Severity) - rank(b.Severity)
	})

	holdCount, warnCount := 0, 0
	for _, f := range r.Findings {
		if f.Severity == "hold" {
			holdCount++
		} else {
			warnCount++
		}
	}
	switch {
	case holdCount > 0:
		r.Verdict = "hold"
	case warnCount > 0 || len(r.CoverageGaps) > 0:
		r.Verdict = "check"
	default:
		r.Verdict = "clean"
	}
	r.Next = reviewNextAction(r)
	return r, 0, nil
}

func evaluatePolicyDrift(ctx context.Context, checkoutDir, baseOID string, reveal bool) reviewPolicy {
	if checkoutDir == "" || baseOID == "" {
		return reviewPolicy{Status: "unavailable", Reason: "local base ref unavailable; policy diff skipped"}
	}
	baseFiles, err := policy.ScanGitRef(ctx, checkoutDir, baseOID)
	if err != nil {
		return reviewPolicy{Status: "unavailable", Reason: "cannot read baseline policy files from local Git base"}
	}
	candFiles, err := policy.Scan(checkoutDir, nil)
	if err != nil {
		return reviewPolicy{Status: "unavailable", Reason: "cannot scan current checkout policy files"}
	}
	if len(baseFiles) == 0 && len(candFiles) == 0 {
		return reviewPolicy{Status: "no_policy_files"}
	}
	rep := policy.Compare(baseFiles, candFiles, nil, reveal)
	status := "unchanged"
	if len(rep.Changes) > 0 {
		status = "changed"
	}
	return reviewPolicy{
		Status:         status,
		BaselineFiles:  rep.Baseline.Files,
		CandidateFiles: rep.Candidate.Files,
		Changes:        rep.Changes,
	}
}

func sameCanonicalDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && filepath.Clean(ra) == filepath.Clean(rb)
}

func evaluateSessionVerification(ctx context.Context, checkoutDir string, opts reviewOptions) reviewVerification {
	if checkoutDir == "" {
		return reviewVerification{Status: "error", Reason: "checkout directory unavailable"}
	}
	home, err := os.UserHomeDir()
	if err != nil && opts.dir == "" {
		return reviewVerification{Status: "error", Reason: "cannot locate local session directories"}
	}
	agent := opts.agent
	if agent == "" {
		agent = "all"
	}
	inventory := verify.Inventory{SoftLimit: true}
	for _, root := range serveRoots(home, agent, opts.dir, false, false) {
		if _, err := os.Stat(root.Path); errors.Is(err, os.ErrNotExist) && opts.dir == "" {
			continue
		}
		if err := inventory.AddRoot(ctx, root.Agent, root.Path); err != nil {
			return reviewVerification{Status: "error", Reason: fmt.Sprintf("cannot scan %s sessions: %s", root.Agent, err.Error())}
		}
	}
	return reviewInventory(ctx, checkoutDir, opts, inventory)
}

func reviewInventory(ctx context.Context, checkoutDir string, opts reviewOptions, inventory verify.Inventory) reviewVerification {
	// A soft scan can still list candidates, but cannot establish uniqueness
	// or whether a worker was among the omitted files.
	var incomplete string
	if inventory.Omitted > 0 {
		incomplete = fmt.Sprintf("metadata scan limit omitted %d sources; narrow discovery with --agent and --dir", inventory.Omitted)
		if opts.content {
			return reviewVerification{Status: "error", Reason: incomplete}
		}
	}
	var choices []verify.Candidate
	for _, c := range inventory.Sources {
		if c.IsChild() {
			continue
		}
		if !sameCanonicalDir(c.Dir, checkoutDir) {
			continue
		}
		if opts.session != "" && c.ID != opts.session {
			continue
		}
		choices = append(choices, c)
	}
	slices.SortStableFunc(choices, func(a, b verify.Candidate) int { return b.Modified.Compare(a.Modified) })

	list := make([]verifyChoice, 0, len(choices))
	for _, c := range choices {
		list = append(list, verifyChoice{Agent: c.Agent, Session: c.ID, Modified: c.Modified.UTC().Format("2006-01-02T15:04:05Z")})
	}
	if !opts.content {
		return reviewVerification{Status: "content_disabled", Candidates: list, Reason: incomplete}
	}
	if len(choices) == 0 {
		return reviewVerification{Status: "no_session"}
	}
	if len(choices) > 1 && !opts.latest {
		return reviewVerification{Status: "ambiguous_sessions", Candidates: list}
	}

	parent := choices[0]
	selected, err := verificationFamily(parent, inventory.Sources)
	if err != nil {
		return reviewVerification{Status: "error", Reason: err.Error() + "; narrow discovery with --agent and --dir"}
	}
	if len(selected)-1 > maxVerifyRelated {
		return reviewVerification{Status: "error", Reason: fmt.Sprintf("%d worker candidates exceed the maximum of %d; inspect selected sources with agentview verify --file and --related", len(selected)-1, maxVerifyRelated)}
	}
	files := make([]verifyFile, 0, len(selected))
	for _, c := range selected {
		if !c.Unchanged() {
			return reviewVerification{Status: "error", Reason: "session changed after discovery; retry on stable sources"}
		}
		files = append(files, verifyFile{agent: c.Agent, path: c.Path})
	}
	sources, err := readVerifyGroup(ctx, files, opts.maxRecord, "local")
	if err != nil {
		return reviewVerification{Status: "error", Agent: parent.Agent, SessionID: parent.ID, Reason: err.Error()}
	}
	for i, c := range selected {
		if !c.Unchanged() || !matchesVerifyIdentity(c, sources[i]) {
			return reviewVerification{Status: "error", Reason: "session changed or identity is ambiguous; retry on stable sources"}
		}
	}

	summary := summarizeVerification(files, sources)
	parentFull := verify.Analyze(sources[0])

	cliVersion := ""
	for _, ev := range sources[0] {
		if ev.AgentContext.CLIVersion != "" {
			cliVersion = ev.AgentContext.CLIVersion
			break
		}
	}
	v := reviewVerification{
		Status:           "analyzed",
		Agent:            parent.Agent,
		CLIVersion:       cliVersion,
		SessionID:        parent.ID,
		ScopeTransitions: len(parentFull.ScopeTransitions),
		DelegationsTotal: len(summary.Delegations),
		Summary:          &summary,
	}
	for _, d := range summary.Delegations {
		if d.Status != "returned" {
			v.DelegationsOpen++
		}
		if parent.Agent == "codex" && observe.CodexHidesSpawnMetadata(cliVersion) && d.Child == 0 {
			v.CodexLineageHidden = true
		}
	}
	if parent.Agent == "codex" && observe.CodexHidesSpawnMetadata(cliVersion) && len(summary.Related) == 0 && summary.Parent.Gaps["delegated_agent"] > 0 {
		v.CodexLineageHidden = true
	}
	allSources := append([]sourceSummary{summary.Parent}, summary.Related...)
	for _, src := range allSources {
		for _, c := range src.Checks {
			v.TotalChecks++
			switch c.Status {
			case verify.PassingAfterLastEdit, verify.PassingNoEditRecorded:
				v.PassingAfterEdit++
			case verify.PassingPredatesEdit, verify.FailingPredatesEditNoRerun:
				v.StaleChecks++
			case verify.FailingLatest:
				v.FailingChecks++
			}
		}
	}
	return v
}

func addVerificationFindings(r *reviewReport) {
	v := r.Verification
	if v.Summary == nil {
		return
	}
	s := v.Summary
	var ambiguousTools, emptyTools, changeTools []string
	addUnique := func(dst *[]string, val string) {
		if !slices.Contains(*dst, val) {
			*dst = append(*dst, val)
		}
	}
	ambiguousCount, emptyCount, changeCount := 0, 0, 0

	checkSource := func(label string, src sourceSummary) {
		if src.Gaps["analysis_limit"] > 0 {
			r.CoverageGaps = append(r.CoverageGaps, label+": analysis limit reached; checks withheld")
			return
		}
		if src.LastEdit != nil && len(src.Checks) == 0 {
			r.Findings = append(r.Findings, reviewFinding{
				Severity: "hold",
				Category: "verify",
				Code:     "no_check_after_edit",
				Summary:  fmt.Sprintf("No recognized check ran after edits in %s (%s)", label, src.Agent),
			})
		}
		for _, c := range src.Checks {
			scope := c.Tool
			if c.Narrow {
				scope += " (narrow)"
			}
			switch c.Status {
			case verify.FailingLatest:
				r.Findings = append(r.Findings, reviewFinding{
					Severity: "hold",
					Category: "verify",
					Code:     "failing_check",
					Summary:  fmt.Sprintf("Failing check · %s failed in %s", scope, label),
				})
			case verify.FailingPredatesEditNoRerun:
				r.Findings = append(r.Findings, reviewFinding{
					Severity: "hold",
					Category: "verify",
					Code:     "failing_predates_edit",
					Summary:  fmt.Sprintf("Unresolved failure · %s failed before a later edit with no rerun", scope),
				})
			case verify.PassingPredatesEdit:
				r.Findings = append(r.Findings, reviewFinding{
					Severity: "hold",
					Category: "verify",
					Code:     "stale_check",
					Summary:  fmt.Sprintf("Stale check · %s passed before a later edit in %s", scope, label),
				})
			case verify.RanNoTests:
				emptyCount++
				addUnique(&emptyTools, c.Tool)
			case verify.OnlyAmbiguous, "ordering_not_established":
				ambiguousCount++
				addUnique(&ambiguousTools, c.Tool)
			}
			if c.PossibleChange {
				changeCount++
				addUnique(&changeTools, c.Tool)
			}
		}
	}

	checkSource("primary session", s.Parent)
	for i, rel := range s.Related {
		checkSource(fmt.Sprintf("%s worker +%d", rel.Relationship, i+1), rel)
	}
	if emptyCount > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "verify",
			Code:     "ran_no_tests",
			Summary:  fmt.Sprintf("%s executed 0 tests (%s)", statusCount(emptyCount, "check", "checks"), strings.Join(emptyTools, ", ")),
		})
	}
	if ambiguousCount > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "verify",
			Code:     "ambiguous_check",
			Summary:  fmt.Sprintf("%s with unclear outcome or edit order (%s)", statusCount(ambiguousCount, "check", "checks"), strings.Join(ambiguousTools, ", ")),
		})
	}
	if changeCount > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "verify",
			Code:     "possible_change_after_check",
			Summary:  fmt.Sprintf("Possible unobserved file change after %s (%s)", statusCount(changeCount, "check", "checks"), strings.Join(changeTools, ", ")),
		})
	}
	if v.ScopeTransitions > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "hold",
			Category: "verify",
			Code:     "narrow_after_wider_failure",
			Summary:  fmt.Sprintf("%s: focused pass recorded after a wider failure", statusCount(v.ScopeTransitions, "scope transition", "scope transitions")),
		})
	}
	if v.DelegationsOpen > 0 {
		r.Findings = append(r.Findings, reviewFinding{
			Severity: "warn",
			Category: "delegation",
			Code:     "unresolved_delegation",
			Summary:  fmt.Sprintf("%s without a confirmed matching return", statusCount(v.DelegationsOpen, "delegated worker", "delegated workers")),
		})
	}
	if v.CodexLineageHidden {
		r.CoverageGaps = append(r.CoverageGaps, fmt.Sprintf("delegation: Codex %s hides spawn-agent lineage metadata by default; child worker tree may be incomplete", v.CLIVersion))
	}
}

func reviewNextAction(r reviewReport) string {
	for _, f := range r.Findings {
		switch f.Code {
		case "unresolved_conflicts", "sibling_conflicts":
			return "Resolve Git conflicts before continuing or merging."
		case "failing_check", "failing_predates_edit":
			return "Inspect the failing test output and rerun the full check after fixing."
		case "policy_changed":
			if len(r.Policy.Changes) > 0 && r.Policy.Changes[0].Path == "" {
				return "Rerun with --policy-paths to identify changed files. The local scan can include untracked or ignored files."
			}
			return "Inspect the policy/CI diff against base and confirm the original checks still cover this change."
		case "stale_check", "no_check_after_edit", "narrow_after_wider_failure":
			return "Rerun the full test suite on the current checkout after the last edit."
		case "unresolved_delegation":
			return "Inspect the unreturned worker session before relying on its work."
		case "uncommitted_changes":
			return "Review or commit uncommitted changes in this checkout before opening a PR."
		case "dirty_sibling_worktrees":
			return "Run agentview status --all to check uncommitted work in sibling worktrees."
		}
	}
	if r.Verification.Status == "content_disabled" && len(r.Verification.Candidates) > 0 {
		return "Rerun with --include-content (and --latest if multiple sessions exist) to verify session tests and delegations."
	}
	if r.Verification.Status == "ambiguous_sessions" {
		return "Rerun with --latest or --agent <provider> --session <id> to include session verification."
	}
	if len(r.CoverageGaps) > 0 {
		return "Inspect the coverage gaps above before relying on this review."
	}
	return "No blocking findings in the observed workspace, policy, and session evidence."
}

func renderReviewText(out *bytes.Buffer, r reviewReport) {
	holdCount, warnCount := 0, 0
	for _, f := range r.Findings {
		if f.Severity == "hold" {
			holdCount++
		} else {
			warnCount++
		}
	}
	verdictLabel := strings.ToUpper(r.Verdict)
	if holdCount+warnCount > 0 {
		fmt.Fprintf(out, "AgentView Review · %s (%d hold · %d warn)\n", verdictLabel, holdCount, warnCount)
	} else {
		fmt.Fprintf(out, "AgentView Review · %s\n", verdictLabel)
	}

	branch := r.Workspace.Branch
	if branch == "" {
		branch = "unknown branch"
	}
	base := "base unavailable"
	if r.Workspace.BaseRef != "" && r.Workspace.BaseOID != "" {
		base = fmt.Sprintf("base %s @ %s", r.Workspace.BaseRef, shortStatusOID(r.Workspace.BaseOID))
	}
	fmt.Fprintf(out, "Checkout  %s · %s · %s\n", branch, statusCount(r.Workspace.TotalWorktrees, "worktree", "worktrees"), base)

	if len(r.Findings) > 0 {
		out.WriteString("\nFindings\n")
		const maxShown = 5
		for i, f := range r.Findings {
			if i == maxShown {
				fmt.Fprintf(out, "  … and %d more (use --json for full list)\n", len(r.Findings)-maxShown)
				break
			}
			tag := "[WARN]"
			if f.Severity == "hold" {
				tag = "[HOLD]"
			}
			fmt.Fprintf(out, "  %s %s\n", tag, f.Summary)
		}
	}

	out.WriteString("\nEvidence\n")
	wsDetail := r.Workspace.State
	if r.Workspace.Ahead != nil && r.Workspace.Behind != nil && (*r.Workspace.Ahead != 0 || *r.Workspace.Behind != 0) {
		wsDetail += fmt.Sprintf(" · %d ahead · %d behind", *r.Workspace.Ahead, *r.Workspace.Behind)
	}
	if r.Workspace.ActionableOthers > 0 {
		wsDetail += fmt.Sprintf(" · %s actionable", statusCount(r.Workspace.ActionableOthers, "sibling", "siblings"))
	}
	fmt.Fprintf(out, "  Workspace     %s\n", wsDetail)

	switch r.Policy.Status {
	case "unchanged":
		fmt.Fprintf(out, "  Policy        %d files checked vs base · unchanged\n", r.Policy.CandidateFiles)
	case "changed":
		fmt.Fprintf(out, "  Policy        %d files checked vs base · %s\n", r.Policy.CandidateFiles, statusCount(len(r.Policy.Changes), "change", "changes"))
	case "no_policy_files":
		out.WriteString("  Policy        no recognized workflow/build/test policy files\n")
	default:
		fmt.Fprintf(out, "  Policy        unavailable (%s)\n", r.Policy.Reason)
	}

	switch r.Verification.Status {
	case "analyzed":
		fmt.Fprintf(out, "  Verification  %s session · %d checks (%d passing after edit · %d stale · %d failing)",
			r.Verification.Agent, r.Verification.TotalChecks, r.Verification.PassingAfterEdit, r.Verification.StaleChecks, r.Verification.FailingChecks)
		if r.Verification.DelegationsTotal > 0 {
			fmt.Fprintf(out, " · %d/%d delegations returned", r.Verification.DelegationsTotal-r.Verification.DelegationsOpen, r.Verification.DelegationsTotal)
		}
		out.WriteByte('\n')
	case "content_disabled":
		fmt.Fprintf(out, "  Verification  skipped (--include-content off; %s found)\n", statusCount(len(r.Verification.Candidates), "candidate session", "candidate sessions"))
	case "ambiguous_sessions":
		fmt.Fprintf(out, "  Verification  %d candidate sessions (pass --latest or --agent/--session)\n", len(r.Verification.Candidates))
		for _, c := range r.Verification.Candidates[:min(3, len(r.Verification.Candidates))] {
			fmt.Fprintf(out, "                %-6s %s · %s\n", c.Agent, c.Session, c.Modified)
		}
	case "no_session":
		out.WriteString("  Verification  no matching local Claude/Codex session for this checkout\n")
	default:
		fmt.Fprintf(out, "  Verification  unavailable (%s)\n", r.Verification.Reason)
	}

	if len(r.CoverageGaps) > 0 {
		out.WriteString("\nCoverage gaps\n")
		for _, g := range r.CoverageGaps {
			fmt.Fprintf(out, "  · %s\n", g)
		}
	}

	fmt.Fprintf(out, "\nNext  %s\n", r.Next)
}
