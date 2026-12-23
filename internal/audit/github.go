package audit

import (
	"strings"

	"github.com/shbhmrzd/agentview/internal/action"
	"github.com/shbhmrzd/agentview/internal/githubproof"
)

// GitHubEvidence is independent of transcript decisions and imported claims.
// A PR can be merged by someone else long after a failed or rejected request.
type GitHubEvidence struct {
	Repository  string             `json:"repository"`
	Number      int                `json:"number"`
	Head        string             `json:"head"`
	Merged      bool               `json:"merged"`
	MergeCommit string             `json:"merge_commit,omitempty"`
	Actor       string             `json:"merged_by,omitempty"`
	MergedAt    string             `json:"merged_at,omitempty"`
	Attribution string             `json:"attribution"`
	Comparisons []GitHubComparison `json:"merge_requests"`
}

type GitHubComparison struct {
	Position
	Match string `json:"match"`
}

func githubEvidence(s githubproof.Snapshot) *GitHubEvidence {
	return &GitHubEvidence{Repository: s.Repository, Number: s.Number, Head: s.Head, Merged: s.Merged, MergeCommit: s.MergeCommit, Actor: s.Actor, MergedAt: s.MergedAt, Attribution: "unproven", Comparisons: []GitHubComparison{}}
}

func (g *GitHubEvidence) compare(source int, c RecordedCall) {
	v := c.intent
	if v.Operation != action.PRMerge {
		return
	}
	// Show each attempt, including retries. Do not assign an outcome based on
	// a unique-looking number, a matching account, or the order of attempts.
	match := "different_target"
	switch {
	case v.Number != g.Number:
	case v.Repository == "":
		match = "missing_repository"
	case !strings.EqualFold(v.Repository, g.Repository):
	case v.Head == "":
		match = "target_only"
	case !strings.EqualFold(v.Head, g.Head):
		match = "different_revision"
	default:
		match = "target_and_revision"
	}
	g.Comparisons = append(g.Comparisons, GitHubComparison{Position{Source: source, Request: c.Request}, match})
}

// CompareGitHub compares the selected PR with recorded requests in this read.
func (r *Reconstruction) CompareGitHub(s githubproof.Snapshot) {
	r.GitHub = githubEvidence(s)
	for _, c := range r.Calls {
		r.GitHub.compare(0, c)
	}
}

// CompareGitHub includes root requests and only uniquely linked descendants.
func (t *TreeReport) CompareGitHub(s githubproof.Snapshot) {
	t.GitHub = githubEvidence(s)
	for _, node := range t.Nodes {
		for _, c := range node.Calls {
			t.GitHub.compare(node.Source, c.RecordedCall)
		}
	}
}
