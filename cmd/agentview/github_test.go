package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/shbhmrzd/agentview/internal/audit"
	"github.com/shbhmrzd/agentview/internal/githubproof"
	"strings"
	"testing"
)

func TestGitHubReviewOptIn(t *testing.T) {
	t.Setenv("GH_TOKEN", "ambient")
	t.Setenv("AGENTVIEW_GITHUB_TOKEN", "explicit")
	calls := 0
	token := ""
	fail := false
	fetch := func(ctx context.Context, repo string, n int, auth string) (githubproof.Snapshot, error) {
		calls++
		if repo != "shbhmrzd/agentview" || n != 237 || auth != token {
			t.Fatal("unexpected network request")
		}
		if fail {
			return githubproof.Snapshot{}, errors.New("unavailable")
		}
		return githubproof.Snapshot{Repository: repo, Number: n, Head: "21fbba77af34f8fbff6744ef7ccbe19f41632eb0", Merged: true, Actor: "reviewer", MergeCommit: strings.Repeat("b", 40), MergedAt: "2026-10-10T00:00:00Z"}, nil
	}
	invoke := func(code int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		rc := runAuditWithGitHub(context.Background(), args, &out, &errs, fetch)
		if rc != code || code != 0 && out.Len() != 0 || code == 0 && errs.Len() != 0 {
			t.Fatalf("%d: %s %s", rc, out.String(), errs.String())
		}
		return out.String()
	}
	const flag = "--github-pr"
	const target = "shbhmrzd/agentview#237"
	args := actionArgs()
	invoke(0, args...)
	for _, bad := range []string{"", "a/..#1", "a/b#0", "a/b#01", "a/b#-3", "a/b#1?token=private", "https://example.org/a/b#1", "a/b#1#2"} {
		invoke(2, append(actionArgs(), flag, bad)...)
	}
	invoke(2, append(actionArgs(), "--github-auth")...)
	invoke(2, append(actionArgs(), flag, target, flag, target)...)
	invoke(2, "--inventory", "--file", "f", "--session", "s", "--agent", "codex", flag, target)
	invoke(1, append(actionArgs(), "--session", "wrong", flag, target)...)
	if calls != 0 {
		t.Fatal("unexpected network access")
	}
	data := invoke(0, append(actionArgs(), flag, target, "--json")...)
	var tr audit.TreeReport
	if json.Unmarshal([]byte(data), &tr) != nil || tr.GitHub == nil || !tr.GitHub.Merged || len(tr.GitHub.Comparisons) != 1 || tr.GitHub.Comparisons[0].Source != 1 || tr.GitHub.Comparisons[0].Match != "target_and_revision" || tr.GitHub.Attribution != "unproven" || tr.Nodes[1].Calls[1].Service != "unobserved" || tr.Nodes[1].Calls[1].Scope.Status != "outside_scope" {
		t.Fatal(data)
	}
	token = "explicit"
	single := []string{"--reconstruct", "--agent", "codex", "--session", "review-child", "--file", actionDemo + "child.jsonl", flag, target, "--github-auth"}
	text := invoke(0, single...)
	if !strings.Contains(text, "S0 #3") || !strings.Contains(text, "Agent attribution unproven") || strings.Contains(text, token) || strings.Contains(text, "gh pr") {
		t.Fatal(text)
	}
	fail = true
	invoke(1, single...)
	t.Setenv("AGENTVIEW_GITHUB_TOKEN", "")
	invoke(1, single...)
	if calls != 3 {
		t.Fatal(calls)
	}
}
