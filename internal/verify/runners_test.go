package verify

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestClassifyMultiLanguageRunners(t *testing.T) {
	cases := []struct {
		cmd    string
		tool   string
		strict bool
		narrow bool
	}{
		// Python / pytest
		{cmd: "pytest", tool: "pytest", strict: true, narrow: false},
		{cmd: "python3 -m pytest -q", tool: "pytest", strict: true, narrow: false},
		{cmd: "uv run pytest tests/test_auth.py -k login", tool: "pytest", strict: true, narrow: true},
		{cmd: "pytest --collect-only", tool: "pytest", strict: true, narrow: true},
		// Rust / cargo
		{cmd: "cargo test", tool: "cargo test", strict: true, narrow: false},
		{cmd: "cargo test --workspace", tool: "cargo test", strict: true, narrow: false},
		{cmd: "cargo test -p core test_parse", tool: "cargo test", strict: true, narrow: true},
		{cmd: "cargo test --no-run", tool: "cargo test", strict: false, narrow: true},
		{cmd: "cargo check --all-targets", tool: "cargo check", strict: true, narrow: false},
		{cmd: "cargo clippy", tool: "cargo clippy", strict: true, narrow: false},
		// JS / TS
		{cmd: "npm test", tool: "npm test", strict: true, narrow: false},
		{cmd: "npm run test:unit", tool: "npm run test:unit", strict: true, narrow: false},
		{cmd: "pnpm test --filter web", tool: "pnpm test", strict: true, narrow: true},
		{cmd: "yarn test", tool: "yarn test", strict: true, narrow: false},
		{cmd: "node --test", tool: "node --test", strict: true, narrow: false},
		{cmd: "node --test tests/web/files.test.mjs", tool: "node --test", strict: true, narrow: true},
		{cmd: "npx vitest run", tool: "vitest", strict: true, narrow: false},
		{cmd: "npx vitest --watch", tool: "vitest", strict: false, narrow: true},
		{cmd: "npx jest -t cart", tool: "jest", strict: true, narrow: true},
		{cmd: "npx playwright test", tool: "playwright", strict: true, narrow: false},
		// JVM
		{cmd: "mvn test", tool: "mvn test", strict: true, narrow: false},
		{cmd: "./mvnw verify -Dtest=CartTest", tool: "mvn verify", strict: true, narrow: true},
		{cmd: "mvn test -DskipTests", tool: "mvn test", strict: false, narrow: true},
		{cmd: "./gradlew test", tool: "gradle test", strict: true, narrow: false},
		{cmd: "./gradlew :shop:test --tests CartTest", tool: "gradle test", strict: true, narrow: true},
	}

	for _, tc := range cases {
		c := classify(tc.cmd, "/repo")
		if !c.check {
			t.Errorf("%q: expected check=true, got %+v", tc.cmd, c)
			continue
		}
		if c.scope.Tool != tc.tool {
			t.Errorf("%q: tool=%q, want %q", tc.cmd, c.scope.Tool, tc.tool)
		}
		if c.strict != tc.strict {
			t.Errorf("%q: strict=%v (reason=%q), want %v", tc.cmd, c.strict, c.reason, tc.strict)
		}
		if c.scope.Narrow() != tc.narrow {
			t.Errorf("%q: narrow=%v (scope=%+v), want %v", tc.cmd, c.scope.Narrow(), c.scope, tc.narrow)
		}
		if !IsRecognizedTool(c.scope.Tool) {
			t.Errorf("%q: IsRecognizedTool(%q) = false", tc.cmd, c.scope.Tool)
		}
	}
}

func TestRunnerOutcomesPreserveEpistemicRules(t *testing.T) {
	cases := []struct {
		name    string
		tool    string
		filters []string
		failed  bool
		output  string
		want    string
	}{
		{name: "pytest pass", tool: "pytest", output: "=== 12 passed in 0.45s ===", want: OutcomePass},
		{name: "pytest exit 0 without summary", tool: "pytest", output: "done.", want: OutcomeNotResult},
		{name: "pytest exit 0 contradicting failure", tool: "pytest", output: "=== 1 failed, 2 passed in 0.4s ===", want: OutcomeAmbiguous},
		{name: "pytest no tests", tool: "pytest", output: "=== no tests ran in 0.01s ===", want: OutcomeRanNoTests},
		{name: "pytest collect-only", tool: "pytest", filters: []string{"--collect-only"}, output: "5 tests collected", want: OutcomeRanNoTests},
		{name: "cargo test pass", tool: "cargo test", output: "test result: ok. 8 passed; 0 failed; 0 ignored", want: OutcomePass},
		{name: "cargo test 0 passed", tool: "cargo test", output: "test result: ok. 0 passed; 0 failed; 0 ignored", want: OutcomeRanNoTests},
		{name: "cargo test exit 0 without summary", tool: "cargo test", output: "Finished test profile", want: OutcomeNotResult},
		{name: "cargo check pass", tool: "cargo check", output: "Finished `dev` profile", want: OutcomePass},
		{name: "cargo check error contradiction", tool: "cargo check", output: "error[E0308]: mismatched types", want: OutcomeAmbiguous},
		{name: "jest pass", tool: "jest", output: "Tests: 14 passed, 14 total", want: OutcomePass},
		{name: "vitest pass", tool: "vitest", output: "Tests  7 passed (7)", want: OutcomePass},
		{name: "node test pass", tool: "node --test", output: "ℹ tests 10\nℹ pass 10\nℹ fail 0", want: OutcomePass},
		{name: "playwright pass", tool: "playwright", output: "  4 passed (2.1s)", want: OutcomePass},
		{name: "npm test exit 0 no summary", tool: "npm test", output: "> app@1.0.0 test\n> echo ok\nok", want: OutcomeNotResult},
		{name: "npm test fail", tool: "npm test", failed: true, output: "1 failed", want: OutcomeFail},
		{name: "maven pass", tool: "mvn test", output: "[INFO] Tests run: 22, Failures: 0, Errors: 0, Skipped: 0", want: OutcomePass},
		{name: "maven 0 tests", tool: "mvn test", output: "[INFO] Tests run: 0, Failures: 0, Errors: 0", want: OutcomeRanNoTests},
		{name: "gradle build successful alone inconclusive", tool: "gradle test", output: "BUILD SUCCESSFUL in 3s", want: OutcomeNotResult},
		{name: "gradle explicit passed event", tool: "gradle test", output: "CartTest > testDiscount() PASSED\nBUILD SUCCESSFUL in 3s", want: OutcomePass},
		{name: "gradle up-to-date cached", tool: "gradle test", output: "> Task :test UP-TO-DATE\nBUILD SUCCESSFUL", want: OutcomePassCached},
		{name: "truncated output ambiguous", tool: "pytest", output: "Output truncated\n=== 3 passed in 0.1s ===", want: OutcomeAmbiguous},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Check{Scope: Scope{Tool: tc.tool, Filters: tc.filters}}
			applyCheckResult(&c, tc.failed, tc.output, false)
			if c.Outcome != tc.want {
				t.Fatalf("got outcome=%q (reason=%q), want %q", c.Outcome, c.Reason, tc.want)
			}
		})
	}
}

func TestAnalyzePytestPassThenEditIsStale(t *testing.T) {
	exit0 := 0
	events := []observe.Event{
		{
			Agent: "codex", Kind: "session.metadata", RecordCWD: "/repo",
			Source: observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 0, EndOffset: 10},
		},
		{
			Agent: "codex", Kind: "tool.requested", ToolName: "exec_command", ToolCallID: "c1", ContentCaptured: true,
			Content: `{"cmd":"pytest"}`,
			Source:  observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 10, EndOffset: 40},
		},
		{
			Agent: "codex", Kind: "tool.result", ToolName: "exec_command", ToolCallID: "c1", ContentCaptured: true,
			Content: `{"exit_code":0,"output":"=== 5 passed in 0.21s ==="}`,
			Outcome: &observe.Outcome{Status: "success", ExitCode: &exit0},
			Call:    &observe.CallEvidence{Status: "paired", Request: &observe.Event{Source: observe.Source{Generation: 1, Offset: 10}}},
			Source:  observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 40, EndOffset: 80},
		},
		{
			Agent: "codex", Kind: "tool.requested", ToolName: "apply_patch", ToolCallID: "c2", ContentCaptured: true,
			Content: "*** Begin Patch\n*** Update File: app.py\n@@\n-x = 1\n+x = 2\n*** End Patch",
			Source:  observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 80, EndOffset: 140},
		},
		{
			Agent: "codex", Kind: "tool.result", ToolName: "apply_patch", ToolCallID: "c2", ContentCaptured: true,
			Outcome: &observe.Outcome{Status: "success", ExitCode: &exit0},
			Call:    &observe.CallEvidence{Status: "paired", Request: &observe.Event{Source: observe.Source{Generation: 1, Offset: 80}}},
			Source:  observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 140, EndOffset: 160},
		},
		{
			Agent: "codex", Kind: "message.assistant", ContentCaptured: true, Content: "Done.",
			Source: observe.Source{Kind: "jsonl", Path: "/tmp/s.jsonl", Generation: 1, Offset: 160, EndOffset: 180},
		},
	}

	r := Analyze(events)
	if !r.NoCheckAfterLastEdit {
		t.Fatalf("expected NoCheckAfterLastEdit=true, got false")
	}
	if len(r.Scopes) != 1 || r.Scopes[0].Scope.Tool != "pytest" || r.Scopes[0].Status != PassingPredatesEdit {
		t.Fatalf("unexpected scopes: %+v", r.Scopes)
	}
}

func TestInventorySoftLimitAndDeterministicOrdering(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "2026", "12", "31")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(dir, "rollout-a-old.jsonl")
	newer := filepath.Join(dir, "rollout-z-new.jsonl")
	if err := os.WriteFile(older, []byte(`{"timestamp":"2026-12-31T09:00:00Z","type":"session_meta","payload":{"id":"s-old","cwd":"/repo"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte(`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"s-new","cwd":"/repo"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	newTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(older, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	// Full scan must restore lexical path order even though newest was read first.
	var full Inventory
	if err := full.AddRoot(context.Background(), "codex", root); err != nil {
		t.Fatalf("AddRoot: %v", err)
	}
	if len(full.Sources) != 2 || full.Sources[0].ID != "s-old" || full.Sources[1].ID != "s-new" || full.Sources[0].Path >= full.Sources[1].Path {
		t.Fatalf("expected lexical path order [s-old, s-new], got %+v", full.Sources)
	}

	// With SoftLimit and tight remaining budget, newest file is kept and older file is omitted cleanly.
	soft := Inventory{SoftLimit: true, bytes: maxMetadataScanBytes - 120}
	if err := soft.AddRoot(context.Background(), "codex", root); err != nil {
		t.Fatalf("SoftLimit AddRoot should degrade gracefully, got error: %v", err)
	}
	if len(soft.Sources) != 1 || soft.Sources[0].ID != "s-new" || soft.Omitted != 1 {
		t.Fatalf("expected newest session kept and 1 omitted, got sources=%+v omitted=%d", soft.Sources, soft.Omitted)
	}
}
