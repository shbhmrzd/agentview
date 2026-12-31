package verify

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// IsRecognizedTool reports whether tool is a supported check runner name.
func IsRecognizedTool(tool string) bool {
	switch tool {
	case "go test", "go build", "go vet",
		"pytest",
		"cargo test", "cargo check", "cargo clippy",
		"npm test", "pnpm test", "yarn test",
		"node --test", "vitest", "jest", "playwright",
		"mvn test", "mvn verify", "gradle test":
		return true
	}
	return strings.HasPrefix(tool, "npm run ") ||
		strings.HasPrefix(tool, "pnpm run ") ||
		strings.HasPrefix(tool, "yarn ")
}

func isGoTool(tool string) bool {
	return tool == "go test" || tool == "go build" || tool == "go vet"
}

// matchRunner checks whether words invoke a recognized non-Go check runner.
// Returns the canonical tool name, remaining argument words, and true on match.
func matchRunner(words []word) (tool string, args []word, ok bool) {
	if len(words) == 0 {
		return "", nil, false
	}
	head := words[0].text
	base := path.Base(head)
	switch {
	// Python: pytest, python -m pytest, python3 -m pytest, uv run pytest
	case base == "pytest" || base == "py.test":
		return "pytest", words[1:], true
	case (base == "python" || base == "python3") && len(words) >= 3 && words[1].text == "-m" && words[2].text == "pytest":
		return "pytest", words[3:], true
	case base == "uv" && len(words) >= 3 && words[1].text == "run" && (words[2].text == "pytest" || words[2].text == "py.test"):
		return "pytest", words[3:], true

	// Rust: cargo test|check|clippy
	case base == "cargo" && len(words) >= 2 && (words[1].text == "test" || words[1].text == "check" || words[1].text == "clippy"):
		return "cargo " + words[1].text, words[2:], true

	// Node built-in test runner: node --test ...
	case base == "node" && len(words) >= 2 && words[1].text == "--test":
		return "node --test", words[2:], true

	// JS/TS package managers: npm/pnpm/yarn test or run test*
	case base == "npm" || base == "pnpm":
		if len(words) >= 2 && (words[1].text == "test" || words[1].text == "t") {
			return base + " test", words[2:], true
		}
		if len(words) >= 3 && words[1].text == "run" && testScriptName(words[2].text) {
			return base + " run " + words[2].text, words[3:], true
		}
	case base == "yarn":
		if len(words) >= 2 && words[1].text == "test" {
			return "yarn test", words[2:], true
		}
		if len(words) >= 3 && words[1].text == "run" && testScriptName(words[2].text) {
			return "yarn " + words[2].text, words[3:], true
		}
		if len(words) >= 2 && testScriptName(words[1].text) {
			return "yarn " + words[1].text, words[2:], true
		}

	// Direct / npx JS/TS test runners
	case base == "vitest":
		return "vitest", words[1:], true
	case base == "jest":
		return "jest", words[1:], true
	case base == "playwright" && len(words) >= 2 && words[1].text == "test":
		return "playwright", words[2:], true
	case base == "npx" || base == "pnpx":
		if len(words) >= 2 {
			switch words[1].text {
			case "vitest":
				return "vitest", words[2:], true
			case "jest":
				return "jest", words[2:], true
			case "playwright":
				if len(words) >= 3 && words[2].text == "test" {
					return "playwright", words[3:], true
				}
			}
		}

	// JVM: mvn / ./mvnw test|verify
	case base == "mvn" || base == "mvnw":
		for i := 1; i < len(words); i++ {
			if words[i].text == "test" || words[i].text == "verify" {
				rest := make([]word, 0, len(words)-2)
				rest = append(rest, words[1:i]...)
				rest = append(rest, words[i+1:]...)
				return "mvn " + words[i].text, rest, true
			}
		}

	// JVM: gradle / ./gradlew [:*]test
	case base == "gradle" || base == "gradlew":
		for i := 1; i < len(words); i++ {
			w := words[i].text
			if w == "test" || strings.HasSuffix(w, ":test") || testLike(w) && !strings.HasPrefix(w, "-") {
				rest := make([]word, 0, len(words)-2)
				rest = append(rest, words[1:i]...)
				rest = append(rest, words[i+1:]...)
				if strings.HasSuffix(w, ":test") {
					rest = append(rest, word{text: w})
				}
				return "gradle test", rest, true
			}
		}
	}
	return "", nil, false
}

func testScriptName(name string) bool {
	low := strings.ToLower(name)
	return low == "test" || strings.HasPrefix(low, "test:") || strings.HasPrefix(low, "test-") || strings.HasPrefix(low, "test_") || strings.HasSuffix(low, ":test")
}

// runnerCheckText detects recognized non-Go check runners anywhere in a command
// (e.g. inside pipelines, chains, or wrappers) so they are surfaced as
// ambiguous checks rather than silently unclassified.
var runnerCheckText = regexp.MustCompile(`(?:^|[\s;&|("'` + "`" + `])(?:(?:\./)?(?:mvnw|gradlew)|mvn|gradle|pytest|py\.test|python3?\s+-m\s+pytest|uv\s+run\s+pytest|cargo\s+(?:test|check|clippy)|node\s+--test|(?:npm|pnpm|yarn)\s+(?:test|run\s+test[\w:-]*)|(?:npx|pnpx)\s+(?:vitest|jest|playwright\s+test)|vitest|jest|playwright\s+test)(?:$|[\s;&|)"'` + "`" + `])`)

func runnerMentionTool(cmd string) string {
	m := runnerCheckText.FindString(cmd)
	if m == "" {
		return ""
	}
	fields := strings.Fields(strings.TrimLeft(m, " \t\n;&|(\"'`"))
	words := make([]word, len(fields))
	for i, f := range fields {
		words[i] = word{text: strings.TrimRight(f, ";&|)\"'`")}
	}
	if tool, _, ok := matchRunner(words); ok {
		return tool
	}
	return ""
}

// runnerScope parses arguments for a recognized non-Go check runner.
func runnerScope(tool string, args []word, workdir string, env []string) (Scope, string) {
	s := Scope{Tool: tool, Workdir: workdir, Env: append([]string(nil), env...)}
	sort.Strings(s.Env)
	var reason string
	switch {
	case tool == "pytest":
		reason = parsePytestArgs(&s, args)
	case strings.HasPrefix(tool, "cargo "):
		reason = parseCargoArgs(&s, args)
	case tool == "mvn test" || tool == "mvn verify":
		reason = parseMavenArgs(&s, args)
	case tool == "gradle test":
		reason = parseGradleArgs(&s, args)
	default:
		reason = parseJSArgs(&s, args)
	}
	if len(s.Packages) == 0 {
		s.Packages = []string{"."}
	}
	s.Packages = dedupe(s.Packages)
	sort.Strings(s.Filters)
	return s, reason
}

func parsePytestArgs(s *Scope, args []word) string {
	filterValue := map[string]bool{"-k": true, "-m": true, "--maxfail": true}
	filterBool := map[string]bool{"-x": true, "--exitfirst": true, "--lf": true, "--last-failed": true, "--ff": true, "--failed-first": true, "--sw": true, "--stepwise": true, "--collect-only": true, "--co": true}
	plainValue := map[string]bool{"-r": true, "--tb": true, "-o": true, "--color": true, "--durations": true, "-n": true, "--cov": true, "--cov-report": true, "--junitxml": true, "-W": true, "-c": true, "--rootdir": true}
	plainBool := map[string]bool{"-q": true, "--quiet": true, "-v": true, "--verbose": true, "-vv": true, "-s": true, "--no-header": true, "--strict-markers": true, "--disable-warnings": true, "--no-cov": true, "-p": false}

	var reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return "argument uses shell expansion"
		}
		if !strings.HasPrefix(a.text, "-") || a.text == "-" {
			s.Packages = append(s.Packages, cleanPattern(a.text))
			continue
		}
		name, val, hasVal := strings.Cut(a.text, "=")
		switch {
		case filterBool[name]:
			s.Filters = append(s.Filters, name)
		case filterValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
				val = args[i].text
			}
			s.Filters = append(s.Filters, name+"="+val)
		case plainBool[name]:
		case plainValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
			}
		default:
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
		}
	}
	return reason
}

func parseCargoArgs(s *Scope, args []word) string {
	filterValue := map[string]bool{"-p": true, "--package": true, "--bin": true, "--test": true, "--example": true, "--features": true}
	filterBool := map[string]bool{"--lib": true, "--tests": true, "--doc": true, "--examples": true, "--no-default-features": true, "--all-features": true}
	plainValue := map[string]bool{"--color": true, "--message-format": true, "--target": true, "-j": true, "--jobs": true, "--manifest-path": true, "--profile": true}
	plainBool := map[string]bool{"--workspace": true, "--all": true, "--all-targets": true, "--release": true, "--locked": true, "--offline": true, "--frozen": true, "-q": true, "--quiet": true, "-v": true, "--verbose": true, "--nocapture": true, "--show-output": true, "--": true}

	var reason string
	afterSep := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return "argument uses shell expansion"
		}
		if a.text == "--" {
			afterSep = true
			continue
		}
		if afterSep {
			if a.text == "--nocapture" || a.text == "--show-output" || a.text == "--quiet" || a.text == "-q" {
				continue
			}
			if strings.HasPrefix(a.text, "-") {
				s.Filters = append(s.Filters, a.text)
			} else {
				s.Filters = append(s.Filters, "filter="+a.text)
			}
			continue
		}
		if !strings.HasPrefix(a.text, "-") {
			s.Filters = append(s.Filters, "filter="+a.text)
			continue
		}
		name, val, hasVal := strings.Cut(a.text, "=")
		switch {
		case name == "--no-run":
			s.Filters = append(s.Filters, name)
			if reason == "" {
				reason = "--no-run compiles test binaries without running them"
			}
		case filterBool[name]:
			s.Filters = append(s.Filters, name)
		case filterValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
				val = args[i].text
			}
			s.Filters = append(s.Filters, name+"="+val)
		case plainBool[name]:
		case plainValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
			}
		default:
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
		}
	}
	return reason
}

func parseJSArgs(s *Scope, args []word) string {
	filterValue := map[string]bool{"-t": true, "--testNamePattern": true, "--testPathPattern": true, "--test-name-pattern": true, "-g": true, "--grep": true, "--project": true, "--shard": true, "--filter": true}
	plainValue := map[string]bool{"--reporter": true, "--reporters": true, "--timeout": true, "--workers": true, "--test-reporter": true, "--config": true, "-c": true}
	plainBool := map[string]bool{"--run": true, "--ci": true, "--silent": true, "-s": true, "--verbose": true, "--coverage": true, "--no-coverage": true, "--bail": true, "--no-cache": true, "--passWithNoTests": true, "--color": true, "--no-color": true, "--": true}

	var reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return "argument uses shell expansion"
		}
		if a.text == "--" || (s.Tool == "vitest" && i == 0 && a.text == "run") {
			continue
		}
		if !strings.HasPrefix(a.text, "-") {
			s.Packages = append(s.Packages, cleanPattern(a.text))
			continue
		}
		name, val, hasVal := strings.Cut(a.text, "=")
		switch {
		case name == "--watch" || name == "--watchAll" || name == "-w":
			s.Filters = append(s.Filters, name)
			if reason == "" {
				reason = "watch mode does not establish a single completed test run"
			}
		case filterValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
				val = args[i].text
			}
			s.Filters = append(s.Filters, name+"="+val)
		case plainBool[name]:
		case plainValue[name]:
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
			}
		default:
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
		}
	}
	return reason
}

func parseMavenArgs(s *Scope, args []word) string {
	var reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return "argument uses shell expansion"
		}
		switch {
		case a.text == "-DskipTests" || a.text == "-DskipTests=true" || a.text == "-Dmaven.test.skip=true" || a.text == "-Dmaven.test.skip":
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = a.text + " skips test execution"
			}
		case strings.HasPrefix(a.text, "-Dtest=") || strings.HasPrefix(a.text, "-Dit.test="):
			s.Filters = append(s.Filters, a.text)
		case a.text == "-pl" || a.text == "--projects":
			if i+1 >= len(args) || args[i+1].expands {
				return "flag value missing or expanded"
			}
			i++
			s.Packages = append(s.Packages, args[i].text)
		case a.text == "-q" || a.text == "--quiet" || a.text == "-B" || a.text == "--batch-mode" || a.text == "-e" || a.text == "--errors" || a.text == "-X" || a.text == "--debug" || a.text == "-o" || a.text == "--offline" || a.text == "clean" || strings.HasPrefix(a.text, "-DfailIfNoTests="):
		default:
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(a.text) + " not recognized"
			}
		}
	}
	return reason
}

func parseGradleArgs(s *Scope, args []word) string {
	var reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return "argument uses shell expansion"
		}
		if !strings.HasPrefix(a.text, "-") {
			if strings.HasSuffix(a.text, ":test") {
				s.Packages = append(s.Packages, a.text)
			}
			continue
		}
		name, val, hasVal := strings.Cut(a.text, "=")
		switch name {
		case "-x":
			if i+1 < len(args) && strings.Contains(strings.ToLower(args[i+1].text), "test") {
				s.Filters = append(s.Filters, "-x="+args[i+1].text)
				if reason == "" {
					reason = "-x skips test execution"
				}
				i++
			}
		case "--tests":
			if !hasVal {
				if i+1 >= len(args) || args[i+1].expands {
					return "flag value missing or expanded"
				}
				i++
				val = args[i].text
			}
			s.Filters = append(s.Filters, "--tests="+val)
		case "--no-daemon", "--info", "--quiet", "-q", "--stacktrace", "--rerun-tasks", "--offline", "--console", "--warning-mode", "--continue":
			if (name == "--console" || name == "--warning-mode") && !hasVal && i+1 < len(args) {
				i++
			}
		default:
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
		}
	}
	return reason
}

// applyCheckResult interprets a recorded exit/error status and output for any
// recognized check runner. Exit 0 alone never establishes a test pass without
// consistent runner summary evidence.
func applyCheckResult(c *Check, failed bool, text string, jsonOutput bool) {
	if isGoTool(c.Scope.Tool) {
		goResult(c, failed, text, jsonOutput)
		return
	}
	if failed {
		c.Outcome = OutcomeFail
		return
	}
	if clippedOutput.MatchString(text) {
		c.Outcome, c.Reason = OutcomeAmbiguous, "test output is truncated"
		return
	}
	switch {
	case c.Scope.Tool == "pytest":
		if hasFilter(c.Scope, "--collect-only") || hasFilter(c.Scope, "--co") {
			c.Outcome, c.Reason = OutcomeRanNoTests, "pytest --collect-only lists tests without running them"
			return
		}
		c.Outcome, c.Reason = pytestOutcome(text)
	case c.Scope.Tool == "cargo check" || c.Scope.Tool == "cargo clippy":
		if cargoErrorMarker.MatchString(text) {
			c.Outcome, c.Reason = OutcomeAmbiguous, "cargo output contains error markers contradicting recorded success"
			return
		}
		c.Outcome = OutcomePass
	case c.Scope.Tool == "cargo test":
		c.Outcome, c.Reason = cargoTestOutcome(text)
	case c.Scope.Tool == "mvn test" || c.Scope.Tool == "mvn verify":
		c.Outcome, c.Reason = mavenOutcome(text)
	case c.Scope.Tool == "gradle test":
		c.Outcome, c.Reason = gradleOutcome(text)
	default:
		c.Outcome, c.Reason = jsTestOutcome(text)
	}
}

var (
	pytestSummaryPass  = regexp.MustCompile(`(?m)^=+[^\n]*\b([1-9]\d*)\s+passed\b[^\n]*=+$|^\s*([1-9]\d*)\s+passed\b.*in\s+[0-9.]+s`)
	pytestSummaryFail  = regexp.MustCompile(`(?m)\b[1-9]\d*\s+(?:failed|errors?)\b|^=+\s*(?:FAILURES|ERRORS)\s*=+$|^FAILED\s+`)
	pytestNoTests      = regexp.MustCompile(`(?m)no tests ran|collected 0 items`)
	cargoErrorMarker   = regexp.MustCompile(`(?m)^error(?:\[E\d+\])?:`)
	cargoTestSummary   = regexp.MustCompile(`(?m)^test result:\s+(ok|FAILED)\.\s+(\d+)\s+passed;\s+(\d+)\s+failed;`)
	mavenTestSummary   = regexp.MustCompile(`(?m)Tests run:\s*(\d+),\s*Failures:\s*(\d+),\s*Errors:\s*(\d+)`)
	gradlePassedEvent  = regexp.MustCompile(`(?m)\bPASSED\b|(\d+)\s+tests?\s+completed,\s*0\s+failed`)
	gradleFailedEvent  = regexp.MustCompile(`(?m)\bFAILED\b|(\d+)\s+tests?\s+completed,\s*[1-9]\d*\s+failed`)
	gradleCachedOrNone = regexp.MustCompile(`(?m)> Task [:\w-]*test\s+(UP-TO-DATE|FROM-CACHE|NO-SOURCE)`)
	jsFailMarker       = regexp.MustCompile(`(?m)^\s*(?:FAIL\s|not ok\s|Bail out!|[1-9]\d*\s+failed\b|[1-9]\d*\s+failing\b|(?:#|ℹ)\s+(?:fail|cancelled)\s+[1-9]\d*)`)
	jsSummaryPass      = regexp.MustCompile(`(?m)(?:Tests:\s+[^\n]*\b[1-9]\d*\s+passed\b|Tests\s+[^\n]*\b[1-9]\d*\s+passed\b|\b[1-9]\d*\s+passed\s+\([^)]+\)|\b[1-9]\d*\s+passing\b)`)
	jsZeroTests        = regexp.MustCompile(`(?m)(?:No test files found|\b0 passed|\b0 passing\b)`)
)

func pytestOutcome(text string) (string, string) {
	if pytestSummaryFail.MatchString(text) {
		return OutcomeAmbiguous, "pytest output contradicts the recorded success"
	}
	if pytestSummaryPass.MatchString(text) {
		return OutcomePass, ""
	}
	if pytestNoTests.MatchString(text) {
		return OutcomeRanNoTests, "pytest reported no tests ran"
	}
	return OutcomeNotResult, "no pytest summary line in the output"
}

func cargoTestOutcome(text string) (string, string) {
	matches := cargoTestSummary.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return OutcomeNotResult, "no cargo test result summary in the output"
	}
	passed := 0
	for _, m := range matches {
		p, _ := strconv.Atoi(m[2])
		f, _ := strconv.Atoi(m[3])
		if m[1] != "ok" || f > 0 {
			return OutcomeAmbiguous, "cargo test output contradicts the recorded success"
		}
		passed += p
	}
	if passed == 0 {
		return OutcomeRanNoTests, "cargo test ran 0 tests"
	}
	return OutcomePass, ""
}

func mavenOutcome(text string) (string, string) {
	matches := mavenTestSummary.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return OutcomeNotResult, "no Maven Tests run summary in the output"
	}
	totalRun := 0
	for _, m := range matches {
		run, _ := strconv.Atoi(m[1])
		fails, _ := strconv.Atoi(m[2])
		errs, _ := strconv.Atoi(m[3])
		if fails > 0 || errs > 0 {
			return OutcomeAmbiguous, "Maven test output contradicts the recorded success"
		}
		totalRun += run
	}
	if totalRun == 0 {
		return OutcomeRanNoTests, "Maven reported 0 tests run"
	}
	return OutcomePass, ""
}

func gradleOutcome(text string) (string, string) {
	if gradleFailedEvent.MatchString(text) {
		return OutcomeAmbiguous, "Gradle test output contradicts the recorded success"
	}
	if mavenTestSummary.MatchString(text) {
		return mavenOutcome(text)
	}
	if gradlePassedEvent.MatchString(text) {
		return OutcomePass, ""
	}
	if m := gradleCachedOrNone.FindStringSubmatch(text); m != nil {
		if m[1] == "NO-SOURCE" {
			return OutcomeRanNoTests, "Gradle reported NO-SOURCE for test task"
		}
		return OutcomePassCached, "Gradle reported a cached/up-to-date test task"
	}
	return OutcomeNotResult, "no Gradle test execution evidence in the output (BUILD SUCCESSFUL alone is inconclusive)"
}

var (
	nodeCount = regexp.MustCompile(`^(#|ℹ)\s+(tests|suites|pass|fail|cancelled|skipped|todo)\b(.*)$`)
	tapLine   = regexp.MustCompile(`^(?:TAP version |ok\s+\d+\b)`)
)

// A TAP "ok" can describe a skipped or TODO test. Require one consistent
// set of runner totals, including the compact tests/pass/fail format.
func nodeTestOutcome(text string) (string, string) {
	counts := make(map[string]int64)
	var prefix string
	var tap bool
	for raw := range strings.Lines(text) {
		line := strings.TrimSpace(raw)
		if !tap && tapLine.MatchString(line) {
			tap = true
		}
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "ℹ") {
			continue
		}
		m := nodeCount.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if _, seen := counts[m[2]]; seen || (prefix != "" && prefix != m[1]) {
			return OutcomeAmbiguous, "multiple or inconsistent Node test summaries"
		}
		prefix = m[1]
		n, err := strconv.ParseUint(strings.TrimSpace(m[3]), 10, 32)
		if err != nil {
			return OutcomeAmbiguous, "invalid Node test count"
		}
		counts[m[2]] = int64(n)
	}
	if !tap && len(counts) == 0 {
		return "", ""
	}
	_, tests := counts["tests"]
	_, pass := counts["pass"]
	_, fail := counts["fail"]
	if !tests || !pass || !fail || (len(counts) != 3 && len(counts) != 7) {
		return OutcomeNotResult, "incomplete Node test summary"
	}
	if counts["fail"] != 0 || counts["cancelled"] != 0 ||
		counts["tests"] != counts["pass"]+counts["skipped"]+counts["todo"] {
		return OutcomeAmbiguous, "Node test counts contradict the recorded success"
	}
	if counts["pass"] == 0 {
		return OutcomeRanNoTests, "Node reported no tests or only skipped or TODO tests"
	}
	return OutcomePass, ""
}

func jsTestOutcome(text string) (string, string) {
	if jsFailMarker.MatchString(text) {
		return OutcomeAmbiguous, "test output contradicts the recorded success"
	}
	if outcome, reason := nodeTestOutcome(text); outcome != "" {
		return outcome, reason
	}
	if jsSummaryPass.MatchString(text) {
		return OutcomePass, ""
	}
	if jsZeroTests.MatchString(text) {
		return OutcomeRanNoTests, "test runner reported 0 tests executed"
	}
	return OutcomeNotResult, "no recognized test runner summary in the output"
}
