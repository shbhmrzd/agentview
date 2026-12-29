package verify

import (
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestMultiLanguageClassification(t *testing.T) {
	cases := []struct {
		cmd      string
		tool     string
		strict   bool
		narrow   bool
		packages string
		filters  string
	}{
		// Python: pytest
		{cmd: "pytest", tool: "pytest", strict: true, narrow: false, packages: "."},
		{cmd: "pytest -q tests/test_api.py", tool: "pytest", strict: true, narrow: true, packages: "tests/test_api.py"},
		{cmd: "python3 -m pytest -k login", tool: "pytest", strict: true, narrow: true, packages: ".", filters: "-k=login"},
		{cmd: "uv run pytest tests/unit/test_a.py::TestA::test_ok", tool: "pytest", strict: true, narrow: true, packages: "tests/unit/test_a.py::TestA::test_ok"},
		{cmd: "pytest --collect-only", tool: "pytest", strict: false, narrow: true, packages: ".", filters: "--collect-only"},
		// Rust: cargo
		{cmd: "cargo test", tool: "cargo test", strict: true, narrow: false, packages: "."},
		{cmd: "cargo test --workspace", tool: "cargo test", strict: true, narrow: false, packages: "./..."},
		{cmd: "cargo test -p core parse_token", tool: "cargo test", strict: true, narrow: true, packages: "core", filters: "test=parse_token"},
		{cmd: "cargo test --no-run", tool: "cargo test", strict: false, narrow: true, packages: ".", filters: "--no-run"},
		{cmd: "cargo check --all-targets", tool: "cargo check", strict: true, narrow: false, packages: "."},
		{cmd: "cargo clippy --all-targets -- -D warnings", tool: "cargo clippy", strict: true, narrow: false, packages: "."},
		// JS/TS
		{cmd: "npm test", tool: "npm", strict: true, narrow: false, packages: "test"},
		{cmd: "npm run test:unit", tool: "npm", strict: true, narrow: true, packages: "test:unit"},
		{cmd: "pnpm test", tool: "pnpm", strict: true, narrow: false, packages: "test"},
		{cmd: "yarn test -- src/app.test.ts", tool: "yarn", strict: true, narrow: true, packages: "test", filters: "src/app.test.ts"},
		{cmd: "node --test tests/web/app.test.mjs", tool: "node --test", strict: true, narrow: true, packages: "tests/web/app.test.mjs"},
		{cmd: "node --test", tool: "node --test", strict: true, narrow: false, packages: "."},
		{cmd: "npx vitest run", tool: "vitest", strict: true, narrow: false, packages: "."},
		{cmd: "npx jest src/foo.test.ts", tool: "jest", strict: true, narrow: true, packages: "src/foo.test.ts"},
		{cmd: "npx playwright test tests/e2e.spec.mjs", tool: "playwright", strict: true, narrow: true, packages: "tests/e2e.spec.mjs"},
		// JVM
		{cmd: "mvn test", tool: "mvn", strict: true, narrow: false, packages: "test"},
		{cmd: "./mvnw -q clean verify", tool: "mvn", strict: true, narrow: false, packages: "verify"},
		{cmd: "mvn test -Dtest=UserServiceTest#loadsUser", tool: "mvn", strict: true, narrow: true, packages: "test", filters: "-Dtest=UserServiceTest#loadsUser"},
		{cmd: "./gradlew test --no-daemon", tool: "gradle", strict: true, narrow: false, packages: "test"},
		{cmd: "./gradlew :api:test --tests com.example.ApiTest", tool: "gradle", strict: true, narrow: true, packages: ":api:test", filters: "--tests=com.example.ApiTest"},
	}
	for _, tc := range cases {
		c := classify(tc.cmd, "/w")
		if !c.check || c.strict != tc.strict || c.scope.Tool != tc.tool || c.scope.Narrow() != tc.narrow {
			t.Errorf("%q => check=%v strict=%v tool=%q narrow=%v (reason=%q), want strict=%v tool=%q narrow=%v",
				tc.cmd, c.check, c.strict, c.scope.Tool, c.scope.Narrow(), c.reason, tc.strict, tc.tool, tc.narrow)
		}
		if got := strings.Join(c.scope.Packages, " "); got != tc.packages {
			t.Errorf("%q packages = %q, want %q", tc.cmd, got, tc.packages)
		}
		if got := strings.Join(c.scope.Filters, " "); got != tc.filters {
			t.Errorf("%q filters = %q, want %q", tc.cmd, got, tc.filters)
		}
	}
}

func TestMultiLanguageOutcomes(t *testing.T) {
	// Pytest
	for name, tc := range map[string]struct{ out, want string }{
		"pass":       {"3 passed in 0.14s\n", OutcomePass},
		"pass quiet": {"==== 12 passed, 1 skipped in 1.25s ====\n", OutcomePass},
		"no tests":   {"==== no tests ran in 0.02s ====\n", OutcomeRanNoTests},
		"contradict": {"FAILED test_a.py::test_x\n1 failed, 2 passed in 0.40s\n", OutcomeAmbiguous},
		"empty":      {"", OutcomeNotResult},
	} {
		if got, _ := pytestOutcome(tc.out); got != tc.want {
			t.Errorf("pytest %s: got %s, want %s", name, got, tc.want)
		}
	}

	// Cargo test
	for name, tc := range map[string]struct{ out, want string }{
		"pass multi": {"running 2 tests\ntest result: ok. 2 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s\nrunning 0 tests\ntest result: ok. 0 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s\n", OutcomePass},
		"zero":       {"running 0 tests\ntest result: ok. 0 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s\n", OutcomeRanNoTests},
		"contradict": {"test result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out\n", OutcomeAmbiguous},
		"empty":      {"Compiling demo v0.1.0\n", OutcomeNotResult},
	} {
		if got, _ := cargoTestOutcome(tc.out); got != tc.want {
			t.Errorf("cargo %s: got %s, want %s", name, got, tc.want)
		}
	}

	// JS/TS
	for name, tc := range map[string]struct{ out, want string }{
		"node tap":   {"ℹ tests 4\nℹ suites 0\nℹ pass 4\nℹ fail 0\nℹ cancelled 0\nℹ skipped 0\nℹ todo 0\n", OutcomePass},
		"jest":       {"Test Suites: 2 passed, 2 total\nTests:       8 passed, 8 total\n", OutcomePass},
		"vitest":     {"Test Files  3 passed (3)\nTests  14 passed (14)\n", OutcomePass},
		"playwright": {"Running 5 tests using 2 workers\n5 passed (1.8s)\n", OutcomePass},
		"cached":     {"FULL TURBO\nTest Files  1 passed (1)\nTests  2 passed (2)\n", OutcomePassCached},
		"no tests":   {"No tests found, exiting with code 0\n", OutcomeRanNoTests},
		"contradict": {"FAIL src/app.test.ts\nTest Suites: 1 passed, 1 total\nTests:       1 passed, 1 total\n", OutcomeAmbiguous},
		"no summary": {"Done in 0.12s.\n", OutcomeNotResult},
	} {
		if got, _ := jsTestOutcome(tc.out); got != tc.want {
			t.Errorf("js %s: got %s, want %s", name, got, tc.want)
		}
	}

	// Maven & Gradle
	for name, tc := range map[string]struct{ out, want string }{
		"maven pass":       {"[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 0, Time elapsed: 0.1 s\n[INFO] Results:\n[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 0\n[INFO] BUILD SUCCESS\n", OutcomePass},
		"maven no tests":   {"[INFO] No tests to run.\n[INFO] BUILD SUCCESS\n", OutcomeRanNoTests},
		"maven contradict": {"[ERROR] Tests run: 3, Failures: 1, Errors: 0, Skipped: 0\n", OutcomeAmbiguous},
	} {
		if got, _ := mavenOutcome(tc.out); got != tc.want {
			t.Errorf("maven %s: got %s, want %s", name, got, tc.want)
		}
	}

	for name, tc := range map[string]struct{ out, target, want string }{
		"gradle pass":   {"> Task :test\ncom.example.AppTest > runs() PASSED\n2 tests completed\nBUILD SUCCESSFUL\n", "test", OutcomePass},
		"gradle cached": {"> Task :test UP-TO-DATE\nBUILD SUCCESSFUL\n", "test", OutcomePassCached},
		"gradle empty":  {"> Task :test NO-SOURCE\nBUILD SUCCESSFUL\n", "test", OutcomeRanNoTests},
		"gradle fail":   {"> Task :test FAILED\n1 tests completed, 1 failed\n", "test", OutcomeAmbiguous},
	} {
		if got, _ := gradleOutcome(tc.out, tc.target); got != tc.want {
			t.Errorf("gradle %s: got %s, want %s", name, got, tc.want)
		}
	}
}

func TestMultiLanguageAnalyzeEndToEnd(t *testing.T) {
	src := func(off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: 1, Offset: off, EndOffset: off + 10}
	}
	flag := func(v bool) *bool { return &v }
	bash := func(id string, off int64, cmd string) observe.Event {
		return observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", ToolCallID: id, Source: src(off), Content: `{"command":"` + cmd + `"}`, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	edit := func(id string, off int64, file string) observe.Event {
		return observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Edit", ToolCallID: id, Source: src(off), Content: `{"file_path":"` + file + `"}`, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	res := func(req observe.Event, off int64, isErr bool, content string) observe.Event {
		r := req
		return observe.Event{Agent: "claude", Kind: "tool.result", ToolName: req.ToolName, ToolCallID: req.ToolCallID, Source: src(off), IsError: flag(isErr), Content: content, ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &r}}
	}
	reply := observe.Event{Agent: "claude", Kind: "message.assistant", Source: src(900)}

	cases := []struct {
		name, cmd, editFile, output string
	}{
		{"pytest", "pytest", "/w/app.py", "4 passed in 0.21s\n"},
		{"cargo", "cargo test", "/w/src/lib.rs", "test result: ok. 5 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out\n"},
		{"npm", "npm test", "/w/src/index.ts", "Test Files  1 passed (1)\nTests  3 passed (3)\n"},
		{"mvn", "mvn test", "/w/src/Main.java", "[INFO] Tests run: 2, Failures: 0, Errors: 0, Skipped: 0\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c1 := bash("c1", 10, tc.cmd)
			e1 := edit("e1", 30, tc.editFile)
			c2 := bash("c2", 50, tc.cmd)

			// Pass before edit -> PassingPredatesEdit
			rStale := Analyze([]observe.Event{c1, res(c1, 20, false, tc.output), e1, res(e1, 40, false, "ok"), reply})
			if len(rStale.Scopes) != 1 || rStale.Scopes[0].Status != PassingPredatesEdit || !rStale.NoCheckAfterLastEdit {
				t.Fatalf("stale report: %+v", rStale.Scopes)
			}

			// Rerun after edit -> PassingAfterLastEdit
			rFresh := Analyze([]observe.Event{c1, res(c1, 20, false, tc.output), e1, res(e1, 40, false, "ok"), c2, res(c2, 60, false, tc.output), reply})
			if len(rFresh.Scopes) != 1 || rFresh.Scopes[0].Status != PassingAfterLastEdit || rFresh.NoCheckAfterLastEdit {
				t.Fatalf("fresh report: %+v", rFresh.Scopes)
			}
		})
	}
}
