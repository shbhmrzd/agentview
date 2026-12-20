package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

const (
	revisionStatusCmd = "git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none"
	revisionA         = "0123456789012345678901234567890123456789"
	revisionB         = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revisionOK        = "# branch.oid " + revisionA + "\n# branch.head private-branch\n"
	revisionTest      = "go test ./..."
	revisionPass      = "ok  example/cart  0.01s\n"
	revisionRoot      = "/private/worktree"
)

// Read actual provider records through the public reader. The order and result
// of each pair below is the fixture's transcript evidence.
type revisionRun struct{ command, output string }

func readRevision(t *testing.T, agent, session string, runs ...revisionRun) []observe.Event {
	t.Helper()
	var data strings.Builder
	if agent == "codex" {
		fmt.Fprintf(&data, `{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", session, revisionRoot)
	}
	for i, run := range runs {
		if agent == "codex" {
			cmd, _ := json.Marshal(map[string]string{"cmd": run.command})
			out, _ := json.Marshal(map[string]any{"exit_code": 0, "output": run.output})
			fmt.Fprintf(&data, `{"type":"response_item","payload":{"type":"function_call","call_id":"sensitive-%d","name":"exec_command","arguments":%q}}`+"\n", i, cmd)
			fmt.Fprintf(&data, `{"type":"response_item","payload":{"type":"function_call_output","call_id":"sensitive-%d","output":%q}}`+"\n", i, out)
		} else {
			fmt.Fprintf(&data, `{"type":"assistant","sessionId":%q,"cwd":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"sensitive-%d","name":"Bash","input":{"command":%q}}]}}`+"\n", session, revisionRoot, i, run.command)
			fmt.Fprintf(&data, `{"type":"user","sessionId":%q,"cwd":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"sensitive-%d","content":%q,"is_error":false}]}}`+"\n", session, revisionRoot, i, run.output)
		}
	}
	path := filepath.Join(t.TempDir(), session+".jsonl")
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	events, err := ReadSource(context.Background(), agent, path, observe.DefaultMaxRecordBytes, "local")
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func attemptForRevision(t *testing.T, events []observe.Event) Check {
	t.Helper()
	r := Analyze(events)
	if len(r.Scopes) != 1 || len(r.Scopes[0].Checks) != 1 {
		t.Fatalf("want one attempt, got %v", r.Scopes)
	}
	return r.Scopes[0].Checks[0].Check
}

func TestRevisionRecordedCommitOnly(t *testing.T) {
	git := revisionRun{revisionStatusCmd, revisionOK}
	other := revisionRun{"git --no-optional-locks status -b --ignore-submodules=none -uall --porcelain=v2", strings.Replace(revisionOK, revisionA, revisionB, 1) + "# branch.upstream origin/private-branch\n# branch.ab +1 -0\n"}
	for _, agent := range []string{"codex", "claude"} {
		t.Run(agent, func(t *testing.T) {
			p := readRevision(t, agent, "parent", git)
			c := readRevision(t, agent, "child", git, revisionRun{revisionTest, revisionPass}, git)
			check := attemptForRevision(t, c)
			got := CompareRevision(p, c, check)
			if got.Status != "same_revision" || got.Parent == nil || got.Before == nil || got.After == nil ||
				got.Before.ResultOffset >= check.Request.Offset || got.After.RequestOffset <= check.Result.Offset ||
				got.Parent.ResultOffset != p[len(p)-1].Source.Offset {
				t.Fatalf("want cited matching observations, got %+v", got)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{revisionA, "private-branch", "sensitive-", "worktree", revisionTest, ".jsonl", "example/cart", "passed"} {
				if strings.Contains(string(b), private) {
					t.Errorf("unexpected private data or verdict %q in %s", private, b)
				}
			}
			changed := readRevision(t, agent, "parent", git, other)
			results := CompareRevisions(changed, c, []Check{{}, check, check})
			if len(results) != 3 || results[0].Status != "unknown" || results[1].Status != "different_revision" || results[2].Status != "different_revision" {
				t.Fatalf("latest parent observation must differ for both references to the test: %+v", results)
			}
		})
	}
}

func TestRevisionRequiresCleanUnscopedObservations(t *testing.T) {
	git := revisionRun{revisionStatusCmd, revisionOK}
	test := revisionRun{revisionTest, revisionPass}
	dirty := revisionRun{revisionStatusCmd, revisionOK + "? untracked.go\n"}
	other := revisionRun{revisionStatusCmd, strings.Replace(revisionOK, revisionA, revisionB, 1)}
	edit := revisionRun{"touch changed", ""}
	p := readRevision(t, "codex", "parent", git)
	c := readRevision(t, "codex", "child", git, test, git)
	check := attemptForRevision(t, c)
	for label, runs := range map[string][]revisionRun{
		"later edit":         {git, edit},
		"dirty":              {dirty},
		"scoped status":      {{revisionStatusCmd + " -- pkg", revisionOK}},
		"pipe":               {{revisionStatusCmd + " | head -n 2", revisionOK}},
		"duplicate flag":     {{revisionStatusCmd + " -b", revisionOK}},
		"missing executable": {{strings.TrimPrefix(revisionStatusCmd, "git "), revisionOK}},
		"head only":          {{"git rev-parse HEAD", revisionA}},
		"abbreviated commit": {{revisionStatusCmd, strings.Replace(revisionOK, revisionA, "deadbee", 1)}},
		"truncated":          {{revisionStatusCmd, revisionOK + "Warning: truncated output"}},
		"conflicting commit": {{revisionStatusCmd, revisionOK + other.output}},
	} {
		parent := readRevision(t, "codex", "parent", runs...)
		if got := CompareRevision(parent, c, check); got.Status != "unknown" || got.Reason == "" {
			t.Errorf("%s: %+v", label, got)
		}
	}
	for label, runs := range map[string][]revisionRun{
		"missing before":       {test, git},
		"missing after":        {git, test},
		"dirty before":         {dirty, test, git},
		"dirty after":          {git, test, dirty},
		"intervening mutation": {git, edit, test, git},
		"changed during check": {git, test, other},
		"no tests":             {git, {revisionTest, "?  example/cart  [no test files]\n"}, git},
		"filtered exit":        {git, {revisionTest + " | tail", revisionPass}, git},
	} {
		child := readRevision(t, "codex", "child", runs...)
		if got := CompareRevision(p, child, attemptForRevision(t, child)); got.Status != "unknown" {
			t.Errorf("%s: %+v", label, got)
		}
	}
}

func TestRevisionRequiresDirectPairedEvidence(t *testing.T) {
	git := revisionRun{revisionStatusCmd, revisionOK}
	p := readRevision(t, "codex", "parent", git)
	c := readRevision(t, "codex", "child", git, revisionRun{revisionTest, revisionPass}, git)
	check := attemptForRevision(t, c)
	if len(c) != 7 {
		t.Fatalf("expected session metadata and 3 pairs, got %d rows", len(c))
	}
	for label, mutate := range map[string]func([]observe.Event){
		"overlap":                          func(e []observe.Event) { e[3].Source.Offset = e[2].Source.Offset },
		"out of order":                     func(e []observe.Event) { e[2], e[3] = e[3], e[2] },
		"source changed":                   func(e []observe.Event) { e[6].Source.Generation++ },
		"wrong pair":                       func(e []observe.Event) { e[2].Call = e[4].Call },
		"replayed":                         func(e []observe.Event) { e[2].Inherited = true },
		"missing content":                  func(e []observe.Event) { e[1].ContentCaptured = false },
		"clipped":                          func(e []observe.Event) { e[2].ContentClipped = true },
		"truncated tail":                   func(e []observe.Event) { e[6].PartialRecord = true },
		"different directory":              func(e []observe.Event) { e[3].Content = `{"cmd":"go test ./...","workdir":"/other"}` },
		"unsafe fallback":                  func(e []observe.Event) { e[0].RecordCWD = "" },
		"duplicate args":                   func(e []observe.Event) { e[3].Content = `{"cmd":"touch file","cmd":"go test ./..."}` },
		"running":                          func(e []observe.Event) { e[4].Content = `{"session_id":1,"exit_code":0,"output":"ok"}` },
		"conflicting exit":                 func(e []observe.Event) { e[4].Content = `{"exit_code":1,"exit_code":0,"output":"ok"}` },
		"stale context after turn changed": func(e []observe.Event) { e[1].TurnID = "first"; e[3].TurnID = "second" },
		"incorrect request identity":       func(e []observe.Event) { e[3].ID = "wrong" },
		"second envelope": func(e []observe.Event) {
			e[4].Content = "Exit code: 0\nOutput:\n" + revisionPass + "\nExit code: 1\nOutput:\n"
		},
		"conflicting header": func(e []observe.Event) { e[4].Content = "Exit code: 0\nExit code: 1\nOutput:\n" + revisionPass },
	} {
		child := append([]observe.Event(nil), c...)
		mutate(child)
		if got := CompareRevision(p, child, check); got.Status != "unknown" {
			t.Errorf("%s: %+v", label, got)
		}
	}
}

func TestRevisionAcceptsTerminalTextAndFullSHA256(t *testing.T) {
	git := revisionRun{revisionStatusCmd, strings.Replace(revisionOK, revisionA, strings.Repeat("d", 64), 1)}
	p := readRevision(t, "codex", "parent", git)
	c := readRevision(t, "codex", "child", git, revisionRun{revisionTest, revisionPass}, git)
	for at, out := range map[int]string{2: git.output, 4: revisionPass, 6: git.output} {
		c[at].Content = "Chunk ID: x\nWall time: 2.0 seconds\nProcess exited with code 0\nOutput:\n" + out
	}
	if got := CompareRevision(p, c, attemptForRevision(t, c)); got.Status != "same_revision" {
		t.Fatalf("expected matching SHA-256 from complete terminal envelopes, got %+v", got)
	}
}
