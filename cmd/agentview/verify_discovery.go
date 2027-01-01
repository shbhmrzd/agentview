package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

type verifySelection struct {
	agent, dir, id  string
	content, asJSON bool
	large           bool
	related         []string
	maxRecord       int
	scope           string
}

type verifyChoice struct {
	Agent    string `json:"agent"`
	Session  string `json:"session_id"`
	Modified string `json:"file_modified_utc"`
}

func (s verifySelection) discover(ctx context.Context, out, errOut io.Writer) int {
	code, err := s.runDiscovery(ctx, out)
	if err != nil {
		fmt.Fprintln(errOut, err)
	}
	return code
}

func (s verifySelection) runDiscovery(ctx context.Context, out io.Writer) (int, error) {
	if s.dir != "" && s.agent == "" {
		return 2, errors.New("--dir requires --agent claude or codex")
	}
	if !s.content && (len(s.related) > 0 || s.id != "") {
		return 2, errors.New(verifyNeedsContent)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 1, errors.New("cannot locate current workspace")
	}
	home, err := os.UserHomeDir()
	if err != nil && s.dir == "" {
		return 1, errors.New("cannot locate session roots, use --agent and --dir")
	}
	agent := s.agent
	if agent == "" {
		agent = "all"
	}
	var inventory verify.Inventory
	for _, root := range serveRoots(home, agent, s.dir, false, false) {
		if _, err := os.Stat(root.Path); errors.Is(err, os.ErrNotExist) && s.dir == "" {
			continue
		}
		if err := inventory.AddRoot(ctx, root.Agent, root.Path); err != nil {
			return 1, fmt.Errorf("cannot scan %s sessions: %q", root.Agent, err.Error())
		}
	}
	var choices []verify.Candidate
	for _, c := range inventory.Sources {
		if c.IsChild() {
			continue
		}
		if c.Dir != cwd || s.id != "" && c.ID != s.id {
			continue
		}
		choices = append(choices, c)
	}
	slices.SortStableFunc(choices, func(a, b verify.Candidate) int { return b.Modified.Compare(a.Modified) })
	if !s.content {
		list := make([]verifyChoice, 0, len(choices))
		for _, c := range choices {
			list = append(list, verifyChoice{c.Agent, c.ID, c.Modified.UTC().Format("2006-01-02T15:04:05Z")})
		}
		if s.asJSON {
			if err := json.NewEncoder(out).Encode(struct {
				Version  int            `json:"schema_version"`
				Kind     string         `json:"kind"`
				Sessions []verifyChoice `json:"sessions"`
				Skipped  int            `json:"skipped"`
				Forks    int            `json:"excluded_forks"`
				Helpers  int            `json:"excluded_helpers"`
			}{1, "verification_candidates", list, inventory.Skipped, inventory.Forks, inventory.Helpers}); err != nil {
				return 1, errors.New("cannot write output")
			}
			return 0, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Current workspace · %d candidate sessions\n", len(list))
		if inventory.Forks+inventory.Helpers+inventory.Skipped > 0 {
			fmt.Fprintf(&b, "Across all roots · %d forks and %d helpers excluded · %d missing usable metadata\n", inventory.Forks, inventory.Helpers, inventory.Skipped)
		}
		for _, v := range list {
			fmt.Fprintf(&b, "  %-6s %q · file changed %s\n", v.Agent, v.Session, v.Modified)
		}
		b.WriteString("Run agentview verify --include-content to analyze one match. For multiple sessions add --agent <provider> --session <id>.\n")
		if len(list) == 0 {
			b.WriteString("Check the directory or choose an explicit --agent and --file.\n")
		}
		if _, err = io.WriteString(out, b.String()); err != nil {
			return 1, errors.New("cannot write output")
		}
		return 0, nil
	}
	if len(choices) == 0 {
		return 2, errors.New("no matching session found, run agentview verify to list workspace sessions or use --agent and --file")
	}
	if len(choices) != 1 {
		return 2, fmt.Errorf("%d matching sessions. Run agentview verify to list candidates, then select --agent and --session or use --file.", len(choices))
	}
	parent := choices[0]
	selected, err := verificationFamily(parent, inventory.Sources)
	if err != nil {
		return 2, fmt.Errorf("%w, select an explicit --file", err)
	}
	extra, err := relatedFiles(parent.Agent, s.related)
	if err != nil {
		return 2, err
	}
	if len(selected)-1+len(extra) > maxVerifyRelated {
		return 2, fmt.Errorf("%w, use --file with selected --related paths", errGroupCount)
	}
	files := make([]verifyFile, 0, len(selected)+len(extra))
	for _, c := range selected {
		files = append(files, verifyFile{c.Agent, c.Path})
	}
	files = append(files, extra...)
	sources, err := readSummaryGroup(ctx, files, s.maxRecord, s.scope, s.large)
	if err != nil {
		return 1, err
	}
	for i, c := range selected {
		if !c.Unchanged() || !matchesVerifyIdentity(c, sources[i]) {
			return 1, errors.New("session changed or identity is ambiguous, retry or inspect an explicit --file")
		}
	}
	report := summarizeVerification(files, sources)
	if s.large {
		if err := validateLargeSummary(ctx, report); err != nil {
			return 1, err
		}
	}
	report.Skipped = inventory.Skipped
	report.Forks = inventory.Forks
	report.Helpers = inventory.Helpers
	if report.Skipped > 0 {
		report.Limits = append(report.Limits, fmt.Sprintf("%d sources across the scanned roots lacked usable discovery metadata. Coverage may be incomplete.", report.Skipped))
	}
	if err := writeVerifySummary(out, report, s.asJSON); err != nil {
		return 1, errors.New("cannot write output")
	}
	return 0, nil
}

// A worker may refer to the parent by ID alone. Even a parent copy in
// another checkout makes that reference ambiguous for both verify and review.
func verificationFamily(parent verify.Candidate, candidates []verify.Candidate) ([]verify.Candidate, error) {
	selected := []verify.Candidate{parent}
	for _, c := range candidates {
		if c.Agent == parent.Agent && !c.IsChild() && c.ID == parent.ID && c.Path != parent.Path {
			return nil, errors.New("duplicate session identity across roots")
		}
		if c.ChildOf(parent) {
			selected = append(selected, c)
		}
	}
	return selected, nil
}

func matchesVerifyIdentity(c verify.Candidate, events []observe.Event) bool {
	found := false
	for i := range events {
		e := &events[i]
		if e.Inherited || e.SessionID == "" {
			continue
		}
		if e.SessionID != c.ID || e.AgentContext.ParentThreadID != c.Parent || (e.AgentContext.AgentID != "" && c.Worker != e.AgentContext.AgentID) {
			return false
		}
		if !found && e.WorkingDirectory != "" {
			if filepath.Clean(e.WorkingDirectory) != c.Dir {
				return false
			}
			found = true
		}
	}
	return found
}
