package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

var nativeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$`)
var fullCommit = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// Select binds one explicitly named parent to the physical checkout. The
// caller must revalidate the Git worktree identity, branch and HEAD afterward.
func Select(ctx context.Context, provider, id, root, checkout, head string, includeContent bool) Evidence {
	result := Evidence{Selection: "unavailable"}
	if provider == "" && id == "" {
		return Evidence{Selection: "not_requested"}
	}
	switch provider {
	case "claude", "codex":
		result.Provider = provider
	case "":
		result.Gap = "selection_required"
		return result
	default:
		result.Gap = "unsupported_provider"
		return result
	}
	if !nativeID.MatchString(id) {
		result.Gap = "selection_required"
		return result
	}
	selected, gap := sourceCandidate(ctx, provider, id, root, checkout)
	if gap != "" {
		result.Gap = gap
		return result
	}
	result.Selection = "selected"
	result.Revision = initialRevision(selected.InitialCommit, head)
	if !includeContent {
		result.Gap = "content_not_authorized"
		return result
	}

	events, err := verify.ReadSourceGuarded(ctx, provider, selected.Path, observe.DefaultMaxRecordBytes, "", ownerGuard(selected))
	switch {
	case !currentSource(selected):
		result.Selection, result.Gap, result.Revision = "unavailable", "source_changed", ""
	case errors.Is(err, errMixedOwner):
		result.Selection, result.Gap, result.Revision = "unavailable", "invalid_source", ""
	case errors.Is(err, verify.ErrSourceBytes) || errors.Is(err, verify.ErrSourceEvents):
		result.Gap, result.Revision = "source_limit", ""
	case err != nil:
		result.Gap, result.Revision = "content_unavailable", ""
	default:
		result.Gap = exactSource(events, selected)
		if result.Gap != "" {
			result.Selection, result.Revision = "unavailable", ""
			return result
		}
		report := verify.Analyze(events)
		result.Checks, result.Gap = recordedChecks(report, checkout)
		result.NoCheckAfterEdit = result.Gap != "source_limit" && report.LastEdit != nil && report.NoCheckAfterLastEdit
		if !currentSource(selected) {
			return Evidence{Selection: "unavailable", Provider: provider, Gap: "source_changed"}
		}
	}
	return result
}

var (
	errMixedOwner      = errors.New("mixed source ownership")
	errMalformedSource = errors.New("malformed source")
)

func ownerGuard(source verify.Candidate) func(observe.Record) error {
	var codexMetadata bool
	return func(r observe.Record) error {
		if r.Diagnostic != "" {
			return errMalformedSource
		}
		var row struct {
			Type      string `json:"type"`
			ID        string `json:"sessionId"`
			Agent     string `json:"agentId"`
			Sidechain bool   `json:"isSidechain"`
			Fork      string `json:"forkedFromId"`
		}
		if err := json.Unmarshal(r.Data, &row); err != nil || row.Type == "" {
			return errMalformedSource
		}
		if source.Agent == "codex" && row.Type == "session_meta" {
			if codexMetadata {
				return errMixedOwner
			}
			codexMetadata = true
		}
		if source.Agent == "claude" && (row.ID != "" && row.ID != source.ID ||
			row.Agent != "" || row.Sidechain || row.Fork != "") {
			return errMixedOwner
		}
		return nil
	}
}

func initialRevision(commit, head string) string {
	switch {
	case !fullCommit.MatchString(commit) || !fullCommit.MatchString(head) || len(commit) != len(head):
		return "unknown"
	case strings.EqualFold(commit, head):
		return "matches"
	default:
		return "different"
	}
}

func exactSource(events []observe.Event, selected verify.Candidate) string {
	found := false
	for _, e := range events {
		switch {
		case e.Inherited || e.ParentThreadID != "" || e.ForkedFromID != "" ||
			e.AgentContext.ParentThreadID != "" || e.AgentContext.ForkedFromID != "" ||
			e.AgentContext.AgentID != "" || e.AgentContext.SubagentKind != "":
			return "invalid_source"
		case e.SessionID != "" && e.SessionID != selected.ID:
			return "invalid_source"
		case strings.HasPrefix(e.NativeType, "session_meta:") && e.Kind != "session.metadata":
			return "invalid_source"
		case e.Kind == "record.invalid" || e.Kind == "record.oversized" ||
			e.Kind == "record.incomplete" || e.PartialRecord || e.Source.Generation != 1:
			return "content_unavailable"
		}
		if !found && e.SessionID != "" && e.WorkingDirectory != "" {
			if e.WorkingDirectory != selected.Dir {
				return "checkout_mismatch"
			}
			found = true
		}
	}
	if !found {
		return "invalid_source"
	}
	return ""
}

func recordedChecks(report verify.Report, checkout string) ([]Check, string) {
	for _, gap := range report.Gaps {
		if gap.Type == "analysis_limit" {
			return nil, "source_limit"
		}
	}
	var checks []Check
	for _, row := range report.Scopes {
		if !scopeInsideCheckout(row.Scope, checkout) {
			continue
		}
		var scope string
		switch row.Scope.Tool {
		case "go test":
			scope = "go_test"
		case "go build":
			scope = "go_build"
		case "go vet":
			scope = "go_vet"
		default:
			continue
		}
		for _, entry := range row.Checks {
			if entry.ViaBroaderScope {
				continue
			}
			outcome := "unknown"
			switch entry.Outcome {
			case verify.OutcomePass, verify.OutcomePassCached, verify.OutcomeFail:
				outcome = entry.Outcome
			case verify.OutcomeRanNoTests:
				outcome = "no_tests"
			}
			i := slices.IndexFunc(checks, func(c Check) bool { return c.Scope == scope && c.Outcome == outcome })
			if i >= 0 {
				checks[i].Count++
			} else {
				checks = append(checks, Check{Scope: scope, Outcome: outcome, Count: 1})
			}
		}
	}
	if len(checks) == 0 {
		return nil, "no_recorded_checks"
	}
	return checks, ""
}

func scopeInsideCheckout(scope verify.Scope, checkout string) bool {
	// The selected checkout is the physical directory verified by Git. A
	// nested workdir in a transcript could refer to an alias of another tree.
	if scope.Workdir != checkout {
		return false
	}
	for _, p := range scope.Packages {
		switch {
		case filepath.IsAbs(p):
			if !insideCheckout(p, checkout) {
				return false
			}
		case p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "./"):
			if !insideCheckout(filepath.Join(scope.Workdir, p), checkout) {
				return false
			}
		}
	}
	return true
}

func insideCheckout(dir, checkout string) bool {
	rel, err := filepath.Rel(checkout, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func currentSource(source verify.Candidate) bool {
	physical, err := filepath.EvalSymlinks(source.Path)
	return err == nil && physical == source.Path && source.Unchanged()
}

func sourceCandidate(ctx context.Context, provider, id, root, checkout string) (verify.Candidate, string) {
	if root == "" {
		return verify.Candidate{}, "missing_source"
	}
	physicalRoot, err := filepath.EvalSymlinks(root)
	if errors.Is(err, os.ErrNotExist) {
		return verify.Candidate{}, "missing_source"
	}
	if err != nil || !filepath.IsAbs(physicalRoot) {
		return verify.Candidate{}, "incomplete_scan"
	}
	rootInfo, err := os.Lstat(physicalRoot)
	if err != nil || !rootInfo.IsDir() {
		return verify.Candidate{}, "incomplete_scan"
	}
	physicalCheckout, err := filepath.EvalSymlinks(checkout)
	if err != nil || !filepath.IsAbs(checkout) || physicalCheckout != checkout {
		return verify.Candidate{}, "checkout_mismatch"
	}
	var inventory verify.Inventory
	if err := inventory.AddRootForHandoff(ctx, provider, physicalRoot); err != nil || inventory.Skipped > 0 {
		return verify.Candidate{}, "incomplete_scan"
	}
	after, err := os.Lstat(physicalRoot)
	if err != nil || !os.SameFile(after, rootInfo) {
		return verify.Candidate{}, "incomplete_scan"
	}
	var candidates []verify.Candidate
	for _, candidate := range inventory.Sources {
		if candidate.ID == id {
			candidates = append(candidates, candidate)
		}
	}
	for _, candidate := range candidates {
		if candidate.IsChild() || candidate.Exclusion != "" {
			continue
		}
		for _, other := range candidates {
			if other.Path == candidate.Path {
				continue
			}
			claudeChildDir := filepath.Join(strings.TrimSuffix(candidate.Path, ".jsonl"), "subagents")
			if provider == "claude" && filepath.Dir(other.Path) == claudeChildDir &&
				other.Exclusion == "helper" && other.ChildOf(candidate) && currentSource(other) {
				continue
			}
			return verify.Candidate{}, "ambiguous_source"
		}
		if candidate.Dir != checkout {
			return verify.Candidate{}, "checkout_mismatch"
		}
		if !currentSource(candidate) {
			return verify.Candidate{}, "source_changed"
		}
		return candidate, ""
	}
	if len(candidates) != 0 {
		return verify.Candidate{}, "invalid_source"
	}
	return verify.Candidate{}, "missing_source"
}
