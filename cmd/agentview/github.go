package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/action"
	"github.com/shbhmrzd/agentview/internal/audit"
	"github.com/shbhmrzd/agentview/internal/githubproof"
)

type githubFetch func(context.Context, string, int, string) (githubproof.Snapshot, error)
type pullTarget struct {
	repo   string
	number int
	auth   bool
}

func (p *pullTarget) set(value string) error {
	repo, n, _ := strings.Cut(value, "#")
	number, err := strconv.Atoi(n)
	if p.repo != "" || !action.ValidRepository(repo) || err != nil || number <= 0 || strconv.Itoa(number) != n {
		return errors.New("expected one owner/repository#number")
	}
	p.repo, p.number = repo, number
	return nil
}

type githubReport interface{ CompareGitHub(githubproof.Snapshot) }

// The network destination comes solely from explicit CLI flags. Validate
// the local report first. Never send any transcript, rule, or result.
func (p pullTarget) attach(ctx context.Context, fetch githubFetch, r githubReport) error {
	if p.repo == "" {
		return nil
	}
	token := ""
	if p.auth {
		token = os.Getenv("AGENTVIEW_GITHUB_TOKEN")
		if token == "" || strings.ContainsAny(token, " \t\r\n") {
			return errors.New("--github-auth requires AGENTVIEW_GITHUB_TOKEN")
		}
	}
	s, err := fetch(ctx, p.repo, p.number, token)
	if err != nil {
		return err
	}
	r.CompareGitHub(s)
	return nil
}

func githubSummary(g *audit.GitHubEvidence) string {
	if g == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nGitHub · %s#%d · head %s\n", g.Repository, g.Number, g.Head)
	if g.Merged {
		fmt.Fprintf(&b, "Merged by %q at %s · commit %s\n", g.Actor, g.MergedAt, g.MergeCommit)
	} else {
		fmt.Fprintln(&b, "GitHub reports this PR is not merged.")
	}
	if len(g.Comparisons) == 0 {
		fmt.Fprintln(&b, "No recognized merge request in the linked evidence.")
	}
	for _, c := range g.Comparisons[:min(12, len(g.Comparisons))] {
		fmt.Fprintf(&b, "  %s · merge request · %s\n", location(c.Position), strings.ReplaceAll(c.Match, "_", " "))
	}
	if len(g.Comparisons) > 12 {
		fmt.Fprintln(&b, "Showing 12 merge requests. Use --json for all comparisons.")
	}
	fmt.Fprintln(&b, "Agent attribution unproven. Matching the PR and revision alone cannot establish who caused the merge.")
	return b.String()
}
