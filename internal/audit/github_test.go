package audit

import (
	"github.com/shbhmrzd/agentview/internal/action"
	"github.com/shbhmrzd/agentview/internal/githubproof"
	"testing"
)

func TestGitHubComparisonNeverAssignsAnActorToTheRequest(t *testing.T) {
	s := githubproof.Snapshot{Repository: "repo/Name", Number: 42, Head: "abc", Merged: true, Actor: "reviewer"}
	r := Reconstruction{}
	for i, c := range []struct {
		repo, head string
		n          int
	}{
		{"repo/name", "ABC", 42}, {"repo/name", "abc", 42}, {"repo/name", "", 42}, {"repo/name", "def", 42},
		{"other/name", "abc", 42}, {"", "abc", 42}, {"repo/name", "abc", 43},
	} {
		r.Calls = append(r.Calls, RecordedCall{Request: i + 1, intent: action.Intent{Operation: action.PRMerge, Repository: c.repo, Number: c.n, Head: c.head}})
	}
	r.Calls = append(r.Calls, RecordedCall{intent: action.Intent{Operation: action.PRView, Repository: "repo/name", Number: 42}})
	r.CompareGitHub(s)
	want := []string{"target_and_revision", "target_and_revision", "target_only", "different_revision", "different_target", "missing_repository", "different_target"}
	if len(r.GitHub.Comparisons) != len(want) || r.GitHub.Attribution != "unproven" {
		t.Fatal(r.GitHub)
	}
	for i, c := range r.GitHub.Comparisons {
		if c.Match != want[i] || c.Source != 0 || c.Request != i+1 {
			t.Fatal(c)
		}
	}
}
