package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/workspace"
)

func TestStatusOptionsRejectInvalidArguments(t *testing.T) {
	const private = "private-argument"
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown", []string{"--" + private}},
		{"position", []string{private}},
		{"empty argument", []string{""}},
		{"missing repo", []string{"--repo"}},
		{"empty repo", []string{"--repo="}},
		{"empty base", []string{"--base", ""}},
		{"missing base", []string{"--base", "--json"}},
		{"repeated base", []string{"--base=" + private, "--base", private}},
		{"repeated switch", []string{"--all", "--all"}},
		{"repeated fingerprint", []string{"--fingerprint", "--fingerprint"}},
		{"assigned fingerprint", []string{"--fingerprint=" + private}},
		{"unexpected assignment", []string{"--json=" + private}},
		{"single dash", []string{"-json"}},
		{"positional delimiter", []string{"--", private}},
		{"embedded NUL", []string{"--repo=" + private + "\x00"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runStatusWithScan(t.Context(), tc.args, &out, &errOut, func(context.Context, workspace.Options) (workspace.Report, error) {
				t.Fatal("invalid arguments reached the scan")
				return workspace.Report{}, nil
			})
			if code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "usage") || strings.Contains(errOut.String(), private) {
				t.Fatalf("code %d, stdout %q, stderr %q", code, &out, &errOut)
			}
		})
	}
}

func TestStatusHelpThroughDispatch(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var out, errOut bytes.Buffer
	if code := run(t.Context(), []string{"status", "--help"}, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("help code %d, stderr %q", code, &errOut)
	}
	for _, text := range []string{"--repo", "--base", "--all", "--paths", "--fingerprint", "--json", "Ahead and behind", "does not fetch"} {
		if !strings.Contains(out.String(), text) {
			t.Fatalf("help missing %q: %s", text, &out)
		}
	}
	out.Reset()
	if code := run(t.Context(), []string{"status", "--json"}, &out, &errOut); code != 1 || out.Len() != 0 || errOut.Len() == 0 {
		t.Fatalf("missing Git: code %d, stdout %q, stderr %q", code, &out, &errOut)
	}
}

func TestStatusScanFailure(t *testing.T) {
	const private = "private-ref^"
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{"invalid base", fmt.Errorf("%w: %s", workspace.ErrInvalidBase, private), 2},
		{"outside repo", errors.New("status repository unavailable"), 1},
		{"canceled", context.Canceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runStatusWithScan(t.Context(), []string{"--json", "--base", private}, &out, &errOut, func(_ context.Context, opts workspace.Options) (workspace.Report, error) {
				if opts.Base != private {
					t.Fatalf("base %q", opts.Base)
				}
				return workspace.Report{}, tc.err
			})
			if code != tc.code || out.Len() != 0 || errOut.Len() == 0 || strings.Contains(errOut.String(), private) {
				t.Fatalf("code %d, stdout %q, stderr %q", code, &out, &errOut)
			}
		})
	}
}

func TestStatusRendering(t *testing.T) {
	zero, one := 0, 1
	path := "/tmp/space and\n\x1b\u202etest"
	branch, main := "topic\u202etest", "main"
	oid := strings.Repeat("1", 40)
	ref := "refs/heads/main"
	quiet := workspace.Worktree{Branch: &main, Head: "branch", State: "clean", Changes: &workspace.Changes{}, OID: &oid, Ahead: &zero, Behind: &one, Gaps: []string{}, Action: "none"}
	current := quiet
	current.Key, current.Current, current.Action, current.State = "w1", true, "review_changes", "changed"
	current.Changes = &workspace.Changes{Unstaged: 1}
	conflicted := quiet
	conflicted.Key, conflicted.Action, conflicted.State = "w2", "resolve_conflicts", "conflicted"
	conflicted.Branch, conflicted.Locked = &branch, true
	conflicted.Changes = &workspace.Changes{Conflicts: 1}
	unknown := workspace.Worktree{Key: "w3", Head: "unknown", State: "unknown", Gaps: []string{"filter_config"}, Action: "inspect_checkout"}
	rows := []workspace.Worktree{current, conflicted, unknown}
	for i := 4; i <= 8; i++ {
		row := quiet
		row.Key = fmt.Sprintf("w%d", i)
		if i < 8 {
			row.Ahead, row.Action = &one, "compare_commits"
		} else {
			row.Ahead, row.Behind, row.Gaps = nil, nil, []string{"shallow"}
		}
		rows = append(rows, row)
	}
	report := workspace.Report{SchemaVersion: 1, Kind: "workspace_status", Base: workspace.Base{Ref: &ref, OID: &oid}, Coverage: "partial", Total: len(rows), Worktrees: rows}
	scan := func(_ context.Context, opts workspace.Options) (workspace.Report, error) {
		if opts.IncludePaths {
			report.Worktrees[1].Path = &path
		}
		return report, nil
	}
	var out, errOut bytes.Buffer
	invoke := func(args ...string) string {
		t.Helper()
		out.Reset()
		errOut.Reset()
		if code := runStatusWithScan(t.Context(), args, &out, &errOut, scan); code != 0 || errOut.Len() != 0 {
			t.Fatalf("code %d, stderr %q", code, &errOut)
		}
		return out.String()
	}
	compact := invoke()
	for _, expected := range []string{
		"8 worktrees · local base refs/heads/main @ 11111111 · partial",
		"Here  w1  main  1 unstaged", "w2", "topic\\u202etest", "1 conflict", "locked",
		"w3", "unknown changes", "commit comparison unavailable",
		"2 actionable checkouts · 1 quiet checkout hidden",
		"Gaps  filter_config (1) · shallow (1)", "Next  Inspect unresolved index entries in w2.",
	} {
		if !strings.Contains(compact, expected) {
			t.Errorf("missing %q in compact text:\n%s", expected, compact)
		}
	}
	for _, hidden := range []string{"w6", "w7", "w8", "/tmp/", "\u202e"} {
		if strings.Contains(compact, hidden) {
			t.Errorf("unexpected %q in compact text", hidden)
		}
	}
	all := invoke("--all", "--paths")
	if !strings.Contains(all, "w8") || strings.Contains(all, "hidden") || !strings.Contains(all, `"/tmp/space and\n\x1b\u202etest"`) || strings.ContainsAny(all, "\x1b\u202e") {
		t.Fatalf("unexpected full text: %s", all)
	}
	var decoded workspace.Report
	if err := json.Unmarshal([]byte(invoke("--json", "--all", "--paths")), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Kind != "workspace_status" || len(decoded.Worktrees) != 8 || decoded.Worktrees[1].Path == nil || *decoded.Worktrees[1].Path != path {
		t.Fatalf("unexpected JSON report: %+v", decoded)
	}
}

func TestStatusQuietAndIncompleteAdvice(t *testing.T) {
	for _, tc := range []struct {
		name, coverage string
		state, action  string
		gaps           []string
		want           string
	}{
		{"complete", "complete", "clean", "none", nil, "No local changes or extra commits observed in the checked worktrees."},
		{"missing base", "partial", "clean", "none", []string{"missing_base"}, "No file changes observed. Commit comparison unavailable. Supply a local --base ref."},
		{"shallow", "partial", "clean", "none", []string{"shallow"}, "Inspect the shallow history before relying on commit distances."},
		{"all skipped", "partial", "unknown", "inspect_checkout", []string{"status_unreadable"}, "No checkout could be checked. Inspect the listed gaps manually, starting with w1."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := workspace.Report{
				Total: 1, Coverage: tc.coverage,
				Worktrees: []workspace.Worktree{{Key: "w1", Current: true, State: tc.state, Action: tc.action, Gaps: tc.gaps}},
			}
			var out bytes.Buffer
			renderStatusText(&out, report, false)
			if !strings.Contains(out.String(), "Next  "+tc.want) {
				t.Fatalf("unexpected advice: %s", &out)
			}
		})
	}
}

type statusBrokenWriter struct {
	err    error
	writes int
}

func (w *statusBrokenWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, w.err
}

func TestStatusStopsOnWriteFailure(t *testing.T) {
	for _, args := range [][]string{nil, {"--json"}, {"--help"}} {
		for _, err := range []error{nil, errors.New("private writer error")} {
			writer := &statusBrokenWriter{err: err}
			var errOut bytes.Buffer
			code := runStatusWithScan(t.Context(), args, writer, &errOut, func(context.Context, workspace.Options) (workspace.Report, error) {
				return workspace.Report{}, nil
			})
			if code != 1 || writer.writes != 1 || errOut.String() != "status report write failed\n" {
				t.Fatalf("args %v: code %d, writes %d, stderr %q", args, code, writer.writes, &errOut)
			}
		}
	}
}
