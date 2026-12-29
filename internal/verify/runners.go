package verify

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Multi-language runner recognition and output parsing.
// Each runner keeps AgentView's core epistemic rule: a process exit code alone
// never establishes that tests ran; test runners must print a consistent,
// non-contradictory runner summary.

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiEscape.ReplaceAllString(s, "") }

// isRunnerCheck reports whether words begin a recognized non-Go check runner
// and parses its Scope, ambiguity reason (if any), and whether it is a strict check.
func parseRunnerCheck(words []word, workdir string, env []string) (matched bool, s Scope, reason string) {
	if len(words) == 0 {
		return false, Scope{}, ""
	}
	if ok, scope, r := parsePytest(words, workdir, env); ok {
		return true, scope, r
	}
	if ok, scope, r := parseCargo(words, workdir, env); ok {
		return true, scope, r
	}
	if ok, scope, r := parseJSRunner(words, workdir, env); ok {
		return true, scope, r
	}
	if ok, scope, r := parseJVMRunner(words, workdir, env); ok {
		return true, scope, r
	}
	return false, Scope{}, ""
}

// ---------- Python: pytest ----------

var (
	pytestPlainFlags = map[string]bool{
		"-q": false, "--quiet": false, "-v": false, "-vv": false, "-vvv": false, "--verbose": false,
		"-s": false, "-x": false, "--exitfirst": false, "-ra": false, "-rs": false, "-rf": false,
		"--disable-warnings": false, "--no-header": false, "--no-summary": false,
		"--color": true, "--tb": true, "-o": true, "--override-ini": true, "--maxfail": true,
		"-n": true, "--numprocesses": true, "--durations": true, "-W": true, "--rootdir": true,
		"-c": true, "--cov": true, "--cov-report": true, "--junitxml": true,
	}
	pytestFilterFlags = map[string]bool{
		"-k": true, "-m": true, "--lf": false, "--last-failed": false, "--ff": false, "--failed-first": false,
		"--ignore": true, "--ignore-glob": true, "--deselect": true,
	}
	pytestNoRunFlags = map[string]string{
		"--collect-only": "--collect-only collects tests without running them",
		"--co":           "--co collects tests without running them",
		"--setup-only":   "--setup-only skips test execution",
		"--setup-plan":   "--setup-plan skips test execution",
		"--fixtures":     "--fixtures lists fixtures without running tests",
		"--markers":      "--markers lists markers without running tests",
		"--version":      "--version prints version without running tests",
		"--help":         "--help prints usage without running tests",
		"-h":             "-h prints usage without running tests",
	}
)

func parsePytest(words []word, workdir string, env []string) (bool, Scope, string) {
	var args []word
	switch {
	case words[0].text == "pytest":
		args = words[1:]
	case (words[0].text == "python" || words[0].text == "python3") && len(words) >= 3 && words[1].text == "-m" && words[2].text == "pytest":
		args = words[3:]
	case words[0].text == "uv" && len(words) >= 3 && words[1].text == "run" && words[2].text == "pytest":
		args = words[3:]
	case words[0].text == "uv" && len(words) >= 5 && words[1].text == "run" && (words[2].text == "python" || words[2].text == "python3") && words[3].text == "-m" && words[4].text == "pytest":
		args = words[5:]
	default:
		return false, Scope{}, ""
	}
	s := Scope{Tool: "pytest", Workdir: workdir, Env: append([]string(nil), env...)}
	sort.Strings(s.Env)
	var reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.expands {
			return true, s, "argument uses shell expansion"
		}
		if !strings.HasPrefix(a.text, "-") || a.text == "-" {
			s.Packages = append(s.Packages, cleanRunnerTarget(a.text))
			continue
		}
		name, value, hasValue := strings.Cut(a.text, "=")
		if why, ok := pytestNoRunFlags[name]; ok {
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = why
			}
			continue
		}
		needsValue, filter := pytestFilterFlags[name]
		plain := false
		if !filter {
			needsValue, plain = pytestPlainFlags[name]
		}
		if !filter && !plain {
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
			continue
		}
		if needsValue && !hasValue {
			if i+1 >= len(args) || args[i+1].expands {
				return true, s, "flag value missing or expanded"
			}
			i++
			value, hasValue = args[i].text, true
		}
		if filter {
			if hasValue {
				s.Filters = append(s.Filters, name+"="+value)
			} else {
				s.Filters = append(s.Filters, name)
			}
		}
	}
	if len(s.Packages) == 0 {
		s.Packages = []string{"."}
	}
	s.Packages = dedupe(s.Packages)
	sort.Strings(s.Filters)
	return true, s, reason
}

var (
	pytestFailMarker  = regexp.MustCompile(`^(?:FAIL|FAILED|FAILURES|ERRORS?|INTERNALERROR|Interrupted|!+ .*Interrupt)\b`)
	pytestFailCount   = regexp.MustCompile(`\b[1-9]\d* (?:failed|errors?)\b`)
	pytestSummaryLine = regexp.MustCompile(`^(.+) in \d{1,9}\.\d+s(?: \(\d+:\d\d:\d\d\))?$`)
	pytestFieldPair   = regexp.MustCompile(`^([1-9]\d{0,8}) (passed|skipped|xfailed|xpassed|deselected|failed|errors?|warnings?)$`)
)

func pytestOutcome(text string) (string, string) {
	if clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated"
	}
	clean := strings.TrimSpace(stripANSI(text))
	if clean == "" {
		return OutcomeNotResult, "no pytest summary line in the output"
	}
	rows := strings.Split(strings.ReplaceAll(clean, "\r\n", "\n"), "\n")
	lastNonEmpty := ""
	for i := len(rows) - 1; i >= 0; i-- {
		if strings.TrimSpace(rows[i]) != "" {
			lastNonEmpty = rows[i]
			break
		}
	}
	failureMarker := false
	summaries, okCount, noTestsCount, failedCount := 0, 0, 0, 0
	for _, raw := range rows {
		row := strings.TrimSpace(raw)
		row = strings.Trim(row, "=")
		row = strings.TrimSpace(row)
		if pytestFailMarker.MatchString(row) || pytestFailCount.MatchString(row) {
			failureMarker = true
		}
		m := pytestSummaryLine.FindStringSubmatch(row)
		if m == nil || !(strings.HasPrefix(row, "no tests ran") || len(row) > 0 && row[0] >= '0' && row[0] <= '9') {
			continue
		}
		summaries++
		if raw != lastNonEmpty {
			failureMarker = true
		}
		if m[1] == "no tests ran" {
			noTestsCount++
			continue
		}
		counts := map[string]int{}
		for _, field := range strings.Split(m[1], ", ") {
			pair := pytestFieldPair.FindStringSubmatch(field)
			if pair == nil || counts[pair[2]] > 0 {
				failureMarker = true
				break
			}
			n, _ := strconv.Atoi(pair[1])
			counts[pair[2]] = n
		}
		switch {
		case counts["failed"] > 0 || counts["error"] > 0 || counts["errors"] > 0:
			failedCount++
		case counts["passed"] > 0:
			okCount++
		case counts["skipped"] > 0 || counts["deselected"] > 0 || counts["xfailed"] > 0:
			noTestsCount++
		}
	}
	if failureMarker || summaries > 1 || failedCount > 0 {
		return OutcomeAmbiguous, "pytest output contradicts the recorded success"
	}
	if okCount > 0 {
		return OutcomePass, ""
	}
	if noTestsCount > 0 {
		return OutcomeRanNoTests, "pytest reported no tests executed"
	}
	return OutcomeNotResult, "no pytest summary line in the output"
}

// ---------- Rust: cargo test / check / clippy ----------

var (
	cargoPlainFlags = map[string]bool{
		"--release": false, "--all-targets": false, "--all-features": false, "--quiet": false, "-q": false,
		"--verbose": false, "-v": false, "-vv": false, "--locked": false, "--frozen": false, "--offline": false,
		"--no-fail-fast": false, "--color": true, "-j": true, "--jobs": true, "--target": true,
		"--target-dir": true, "--manifest-path": true, "--message-format": true, "--profile": true,
		"--nocapture": false, "--show-output": false, "--test-threads": true,
	}
	cargoFilterFlags = map[string]bool{
		"--lib": false, "--bins": false, "--examples": false, "--tests": false, "--benches": false, "--doc": false,
		"--bin": true, "--example": true, "--test": true, "--bench": true,
		"--features": true, "-F": true, "--no-default-features": false,
		"--ignored": false, "--include-ignored": false, "--exact": false, "--skip": true,
	}
	cargoNoRunFlags = map[string]string{
		"--no-run": "--no-run compiles tests without running them",
		"--list":   "--list lists tests without running them",
	}
)

func parseCargo(words []word, workdir string, env []string) (bool, Scope, string) {
	if len(words) < 2 || words[0].text != "cargo" {
		return false, Scope{}, ""
	}
	sub := words[1].text
	if sub != "test" && sub != "check" && sub != "clippy" {
		return false, Scope{}, ""
	}
	s := Scope{Tool: "cargo " + sub, Workdir: workdir, Env: append([]string(nil), env...)}
	sort.Strings(s.Env)
	var reason string
	workspace := false
	afterSep := false
	for i := 2; i < len(words); i++ {
		a := words[i]
		if a.expands {
			return true, s, "argument uses shell expansion"
		}
		if a.text == "--" {
			afterSep = true
			continue
		}
		if !afterSep && (a.text == "--workspace" || a.text == "--all") {
			workspace = true
			continue
		}
		if !afterSep && (a.text == "-p" || a.text == "--package" || strings.HasPrefix(a.text, "--package=")) {
			val := ""
			if strings.HasPrefix(a.text, "--package=") {
				val = strings.TrimPrefix(a.text, "--package=")
			} else if i+1 < len(words) && !words[i+1].expands {
				i++
				val = words[i].text
			} else {
				return true, s, "flag value missing or expanded"
			}
			s.Packages = append(s.Packages, val)
			continue
		}
		if !strings.HasPrefix(a.text, "-") {
			if sub == "test" {
				s.Filters = append(s.Filters, "test="+a.text)
			} else if reason == "" {
				reason = "unexpected positional argument " + quote(a.text)
			}
			continue
		}
		name, value, hasValue := strings.Cut(a.text, "=")
		// Allow clippy lint flags after `--` (e.g. `-D warnings`).
		if sub == "clippy" && afterSep {
			if name == "-D" || name == "-W" || name == "-A" || name == "-F" {
				if !hasValue && i+1 < len(words) {
					i++
				}
				continue
			}
		}
		if why, ok := cargoNoRunFlags[name]; ok {
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = why
			}
			continue
		}
		needsValue, filter := cargoFilterFlags[name]
		plain := false
		if !filter {
			needsValue, plain = cargoPlainFlags[name]
		}
		if !filter && !plain {
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
			continue
		}
		if needsValue && !hasValue {
			if i+1 >= len(words) || words[i+1].expands {
				return true, s, "flag value missing or expanded"
			}
			i++
			value, hasValue = words[i].text, true
		}
		if filter {
			if hasValue {
				s.Filters = append(s.Filters, name+"="+value)
			} else {
				s.Filters = append(s.Filters, name)
			}
		}
	}
	if len(s.Packages) == 0 {
		if workspace {
			s.Packages = []string{"./..."}
		} else {
			s.Packages = []string{"."}
		}
	}
	s.Packages = dedupe(s.Packages)
	sort.Strings(s.Filters)
	return true, s, reason
}

var cargoResultLine = regexp.MustCompile(`^test result: (ok|FAILED)\. (\d+) passed; (\d+) failed; (\d+) ignored; (\d+) measured; (\d+) filtered out`)

func cargoTestOutcome(text string) (string, string) {
	if clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated"
	}
	clean := stripANSI(text)
	totalPassed, totalFailed, summaries := 0, 0, 0
	contradiction := false
	for _, raw := range strings.Split(clean, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "error[") || strings.HasPrefix(line, "error: test failed") {
			contradiction = true
		}
		m := cargoResultLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		summaries++
		passed, _ := strconv.Atoi(m[2])
		failed, _ := strconv.Atoi(m[3])
		if m[1] != "ok" || failed > 0 {
			contradiction = true
		}
		totalPassed += passed
		totalFailed += failed
	}
	if contradiction || totalFailed > 0 {
		return OutcomeAmbiguous, "cargo test output contradicts the recorded success"
	}
	if summaries == 0 {
		return OutcomeNotResult, "no cargo test result line in the output"
	}
	if totalPassed > 0 {
		return OutcomePass, ""
	}
	return OutcomeRanNoTests, "cargo test reported 0 tests passed"
}

// ---------- JS / TS: npm, pnpm, yarn, node --test, npx vitest/jest/playwright ----------

var (
	jsScriptTarget  = regexp.MustCompile(`^test(?::[A-Za-z0-9_-]+)*$`)
	jsTestFileArg   = regexp.MustCompile(`^(?:\.\/)?[A-Za-z0-9_][\w.-]*(?:\/[A-Za-z0-9_][\w.-]*)*$`)
	jsSafeFlags     = map[string]bool{"--run": true, "--runInBand": true, "--ci": true, "--watch=false": true, "--silent": true, "--reporter=list": true}
	jsFilterFlags   = map[string]bool{"-t": true, "--testNamePattern": true, "--grep": true, "-g": true, "--test-name-pattern": true}
)

func parseJSRunner(words []word, workdir string, env []string) (bool, Scope, string) {
	head := words[0].text
	switch head {
	case "npm", "pnpm", "yarn":
		if len(words) < 2 {
			return false, Scope{}, ""
		}
		var script string
		idx := 2
		switch words[1].text {
		case "test", "t":
			script = "test"
		case "run":
			if len(words) < 3 || !jsScriptTarget.MatchString(words[2].text) {
				return false, Scope{}, ""
			}
			script = words[2].text
			idx = 3
		default:
			if head != "npm" && jsScriptTarget.MatchString(words[1].text) {
				script = words[1].text
			} else {
				return false, Scope{}, ""
			}
		}
		s := Scope{Tool: head, Workdir: workdir, Packages: []string{script}, Env: append([]string(nil), env...)}
		sort.Strings(s.Env)
		var reason string
		for i := idx; i < len(words); i++ {
			a := words[i]
			if a.expands {
				return true, s, "argument uses shell expansion"
			}
			if a.text == "--" || jsSafeFlags[a.text] {
				continue
			}
			name, val, hasVal := strings.Cut(a.text, "=")
			if jsFilterFlags[name] {
				if !hasVal {
					if i+1 >= len(words) || words[i+1].expands {
						return true, s, "flag value missing or expanded"
					}
					i++
					val = words[i].text
				}
				s.Filters = append(s.Filters, name+"="+val)
				continue
			}
			if !strings.HasPrefix(a.text, "-") && jsTestFileArg.MatchString(a.text) {
				s.Filters = append(s.Filters, cleanRunnerTarget(a.text))
				continue
			}
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(a.text) + " not recognized"
			}
		}
		sort.Strings(s.Filters)
		return true, s, reason

	case "node":
		hasTestFlag := false
		for _, w := range words[1:] {
			if w.text == "--test" {
				hasTestFlag = true
				break
			}
		}
		if !hasTestFlag {
			return false, Scope{}, ""
		}
		s := Scope{Tool: "node --test", Workdir: workdir, Env: append([]string(nil), env...)}
		sort.Strings(s.Env)
		var reason string
		for i := 1; i < len(words); i++ {
			a := words[i]
			if a.expands {
				return true, s, "argument uses shell expansion"
			}
			if a.text == "--test" {
				continue
			}
			name, val, hasVal := strings.Cut(a.text, "=")
			switch name {
			case "--test-reporter", "--test-concurrency", "--test-timeout":
				if !hasVal && i+1 < len(words) {
					i++
				}
			case "--test-name-pattern", "--test-skip-pattern":
				if !hasVal {
					if i+1 >= len(words) || words[i+1].expands {
						return true, s, "flag value missing or expanded"
					}
					i++
					val = words[i].text
				}
				s.Filters = append(s.Filters, name+"="+val)
			case "--test-only":
				s.Filters = append(s.Filters, name)
			default:
				if !strings.HasPrefix(a.text, "-") {
					s.Packages = append(s.Packages, cleanRunnerTarget(a.text))
				} else {
					s.Filters = append(s.Filters, a.text)
					if reason == "" {
						reason = "flag " + quote(name) + " not recognized"
					}
				}
			}
		}
		if len(s.Packages) == 0 {
			s.Packages = []string{"."}
		}
		s.Packages = dedupe(s.Packages)
		sort.Strings(s.Filters)
		return true, s, reason

	case "npx":
		if len(words) < 2 {
			return false, Scope{}, ""
		}
		runner := words[1].text
		idx := 2
		switch runner {
		case "vitest", "jest":
			if runner == "vitest" && len(words) > 2 && words[2].text == "run" {
				idx = 3
			}
		case "playwright":
			if len(words) < 3 || words[2].text != "test" {
				return false, Scope{}, ""
			}
			idx = 3
		default:
			return false, Scope{}, ""
		}
		s := Scope{Tool: runner, Workdir: workdir, Env: append([]string(nil), env...)}
		sort.Strings(s.Env)
		var reason string
		for i := idx; i < len(words); i++ {
			a := words[i]
			if a.expands {
				return true, s, "argument uses shell expansion"
			}
			if jsSafeFlags[a.text] || a.text == "--" {
				continue
			}
			name, val, hasVal := strings.Cut(a.text, "=")
			if name == "--reporter" || name == "--project" || name == "--workers" || name == "-j" || name == "--config" || name == "-c" {
				if !hasVal && i+1 < len(words) {
					i++
				}
				if name == "--project" {
					s.Filters = append(s.Filters, name+"="+val)
				}
				continue
			}
			if jsFilterFlags[name] {
				if !hasVal {
					if i+1 >= len(words) || words[i+1].expands {
						return true, s, "flag value missing or expanded"
					}
					i++
					val = words[i].text
				}
				s.Filters = append(s.Filters, name+"="+val)
				continue
			}
			if !strings.HasPrefix(a.text, "-") {
				s.Packages = append(s.Packages, cleanRunnerTarget(a.text))
				continue
			}
			s.Filters = append(s.Filters, a.text)
			if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
		}
		if len(s.Packages) == 0 {
			s.Packages = []string{"."}
		}
		s.Packages = dedupe(s.Packages)
		sort.Strings(s.Filters)
		return true, s, reason
	}
	return false, Scope{}, ""
}

var (
	jsSummaryRow     = regexp.MustCompile(`^(?:[#ℹ] (?:tests|suites|pass|fail|cancelled|skipped|todo)\b|Test Suites:|Tests:|Test Files\s+\d|Tests\s+\d|Running \d+ tests? using |[0-9]+ passed \()`)
	jsFailPrefix     = regexp.MustCompile(`^(?:FAIL(?:ED)?\b|not ok\b|Bail out!|✖|✘|✗|× |Error:|npm (?:ERR!|error\b)|ELIFECYCLE\b)`)
	jsFailCount      = regexp.MustCompile(`^(?:[#ℹ] (?:fail|cancelled) [1-9]|Errors\s+[1-9]|[1-9]\d* (?:flaky|did not run)\b)`)
	jsFailInline     = regexp.MustCompile(`\b[1-9]\d* (?:failed|failing|(?:unhandled )?errors?)\b`)
	jsNoTestsLine    = regexp.MustCompile(`^No tests found(?:, exiting with code [01])?$`)
	jsNoFilesLine    = regexp.MustCompile(`^No test files found(?:, exiting with code [01])?$`)
	jsCacheLine      = regexp.MustCompile(`(?i)\bcache hit\b|restored from cache|^Cached:\s+[1-9]|FULL TURBO|\[(?:local|remote) cache\b|read the output from (?:the )?cache`)
	pwAnnounced      = regexp.MustCompile(`^Running ([1-9]\d{0,8}) tests? using [1-9]\d* workers?$`)
	pwDone           = regexp.MustCompile(`^([1-9]\d{0,8}) passed \(\d+(?:\.\d+)?(?:ms|s|m|h)\)$`)
	jestTotalsRe     = regexp.MustCompile(`^(?:(.+), )?(\d{1,9}) total$`)
	vitestTotalsRe   = regexp.MustCompile(`^(.+) \((\d{1,9})\)$`)
	jsCountItemRe    = regexp.MustCompile(`^(\d{1,9}) (passed|failed|skipped|todo)$`)
)

func parseJSTotals(line string, jest bool) (passed, failed int, ok bool) {
	var m []string
	if jest {
		m = jestTotalsRe.FindStringSubmatch(line)
	} else {
		m = vitestTotalsRe.FindStringSubmatch(line)
	}
	if m == nil {
		return 0, 0, false
	}
	sep := " | "
	if jest {
		sep = ", "
	}
	seen := map[string]bool{}
	total := 0
	if m[1] != "" {
		for _, item := range strings.Split(m[1], sep) {
			im := jsCountItemRe.FindStringSubmatch(item)
			if im == nil || seen[im[2]] {
				return 0, 0, false
			}
			seen[im[2]] = true
			n, _ := strconv.Atoi(im[1])
			total += n
			if im[2] == "passed" {
				passed = n
			} else if im[2] == "failed" {
				failed = n
			}
		}
	}
	wantTotal, _ := strconv.Atoi(m[2])
	return passed, failed, total == wantTotal
}

func parseNodeTAPCounts(rows []string) (passed, failed int, ok bool) {
	keys := []string{"tests", "suites", "pass", "fail", "cancelled", "skipped", "todo"}
	if len(rows) != len(keys) {
		return 0, 0, false
	}
	counts := map[string]int{}
	prefix := ""
	for i, row := range rows {
		parts := strings.Split(row, " ")
		if len(parts) != 3 || parts[1] != keys[i] {
			return 0, 0, false
		}
		if i == 0 {
			prefix = parts[0]
		} else if parts[0] != prefix {
			return 0, 0, false
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil || n < 0 {
			return 0, 0, false
		}
		counts[keys[i]] = n
	}
	if counts["tests"] != counts["pass"]+counts["fail"]+counts["cancelled"]+counts["skipped"]+counts["todo"] {
		return 0, 0, false
	}
	return counts["pass"], counts["fail"] + counts["cancelled"], true
}

func parseJSTestCounts(rows []string) (passed, failed int, ok bool) {
	if len(rows) == 0 {
		return 0, 0, false
	}
	if strings.HasPrefix(rows[0], "# ") || strings.HasPrefix(rows[0], "ℹ ") {
		return parseNodeTAPCounts(rows)
	}
	if len(rows) != 2 {
		return 0, 0, false
	}
	if strings.HasPrefix(rows[0], "Running ") {
		ann := pwAnnounced.FindStringSubmatch(rows[0])
		done := pwDone.FindStringSubmatch(rows[1])
		if ann != nil && done != nil && ann[1] == done[1] {
			n, _ := strconv.Atoi(done[1])
			return n, 0, true
		}
		return 0, 0, false
	}
	jest := strings.HasPrefix(rows[0], "Test Suites:")
	var filesBody, testsBody string
	if jest {
		if !strings.HasPrefix(rows[1], "Tests:") {
			return 0, 0, false
		}
		filesBody = strings.TrimSpace(strings.TrimPrefix(rows[0], "Test Suites:"))
		testsBody = strings.TrimSpace(strings.TrimPrefix(rows[1], "Tests:"))
	} else {
		if !strings.HasPrefix(rows[0], "Test Files") || !strings.HasPrefix(rows[1], "Tests") {
			return 0, 0, false
		}
		filesBody = strings.TrimSpace(strings.TrimPrefix(rows[0], "Test Files"))
		testsBody = strings.TrimSpace(strings.TrimPrefix(rows[1], "Tests"))
	}
	sp, sf, sok := parseJSTotals(filesBody, jest)
	tp, tf, tok := parseJSTotals(testsBody, jest)
	if !sok || !tok || (tp > 0 && sp == 0) {
		return 0, 0, false
	}
	return tp, tf + sf, true
}

func jsTestOutcome(text string) (string, string) {
	if clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated"
	}
	var rows []string
	failureMarker, cached := false, false
	noTests, noFiles := false, false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(stripANSI(raw))
		if jsSummaryRow.MatchString(line) {
			rows = append(rows, line)
		}
		if jsFailPrefix.MatchString(line) || jsFailCount.MatchString(line) || jsFailInline.MatchString(line) {
			failureMarker = true
		}
		if jsNoTestsLine.MatchString(line) {
			noTests = true
		}
		if jsNoFilesLine.MatchString(line) {
			noFiles = true
		}
		if jsCacheLine.MatchString(line) {
			cached = true
		}
	}
	passed, failed, ok := parseJSTestCounts(rows)
	if failureMarker || (ok && failed > 0) {
		return OutcomeAmbiguous, "test runner output contradicts the recorded success"
	}
	if ok && passed > 0 {
		if noTests || noFiles {
			return OutcomeAmbiguous, "test runner output contains contradictory no-tests markers"
		}
		if cached {
			return OutcomePassCached, "test runner reported a cached result"
		}
		return OutcomePass, ""
	}
	if (ok && passed == 0) || noTests || noFiles {
		return OutcomeRanNoTests, "test runner reported no tests executed"
	}
	return OutcomeNotResult, "no recognized JS/TS test runner summary in the output"
}

// ---------- JVM: Maven & Gradle ----------

var (
	mavenPlainFlags  = map[string]bool{"-B": true, "--batch-mode": true, "-q": true, "--quiet": true, "-ntp": true, "--no-transfer-progress": true}
	gradlePlainFlags = map[string]bool{"--no-daemon": true, "--console=plain": true, "--rerun-tasks": true, "--stacktrace": true, "--info": true}
	gradleTargetRe   = regexp.MustCompile(`^:?(?:[A-Za-z0-9_][A-Za-z0-9_-]*:)*test$`)
	jvmClassRe       = regexp.MustCompile(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$`)
	jvmMethodRe      = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

func parseJVMRunner(words []word, workdir string, env []string) (bool, Scope, string) {
	head := words[0].text
	maven := head == "mvn" || head == "mvnw" || head == "./mvnw"
	gradle := head == "gradle" || head == "gradlew" || head == "./gradlew"
	if !maven && !gradle {
		return false, Scope{}, ""
	}
	tool := "mvn"
	flags := mavenPlainFlags
	if gradle {
		tool = "gradle"
		flags = gradlePlainFlags
	}
	s := Scope{Tool: tool, Workdir: workdir, Env: append([]string(nil), env...)}
	sort.Strings(s.Env)
	clean := false
	target := ""
	var reason string
	for i := 1; i < len(words); i++ {
		a := words[i]
		if a.expands {
			return true, s, "argument uses shell expansion"
		}
		tok := a.text
		if flags[tok] {
			continue
		}
		if !clean && target == "" && tok == "clean" {
			clean = true
			continue
		}
		if target == "" && ((maven && (tok == "test" || tok == "verify")) || (gradle && gradleTargetRe.MatchString(tok))) {
			target = tok
			continue
		}
		if maven && strings.HasPrefix(tok, "-Dtest=") {
			val := strings.TrimPrefix(tok, "-Dtest=")
			parts := strings.Split(val, "#")
			if !jvmClassRe.MatchString(parts[0]) || len(parts) > 2 || (len(parts) == 2 && !jvmMethodRe.MatchString(parts[1])) {
				return true, s, "Maven -Dtest selector not recognized"
			}
			s.Filters = append(s.Filters, tok)
			continue
		}
		if gradle && target != "" && (tok == "--tests" || strings.HasPrefix(tok, "--tests=")) {
			val := ""
			if tok == "--tests" {
				if i+1 >= len(words) || words[i+1].expands {
					return true, s, "flag value missing or expanded"
				}
				i++
				val = words[i].text
			} else {
				val = strings.TrimPrefix(tok, "--tests=")
			}
			if !jvmClassRe.MatchString(val) {
				return true, s, "Gradle --tests selector not recognized"
			}
			s.Filters = append(s.Filters, "--tests="+val)
			continue
		}
		s.Filters = append(s.Filters, tok)
		if reason == "" {
			reason = "argument " + quote(tok) + " not recognized"
		}
	}
	if target == "" {
		return false, Scope{}, ""
	}
	s.Packages = []string{target}
	sort.Strings(s.Filters)
	return true, s, reason
}

var (
	mavenFailRe      = regexp.MustCompile(`^\[ERROR\]|^(?:\[INFO\] )?BUILD FAILURE\b|<<< (?:ERROR|FAILURE)!|There are test failures\.`)
	mavenPrefixRe    = regexp.MustCompile(`^\[(?:INFO|WARNING)\] +`)
	mavenNoTestsRe   = regexp.MustCompile(`^(?:No tests to run|Tests are skipped)\.?$`)
	mavenSurefireRe  = regexp.MustCompile(`^Tests run: (\d{1,9}), Failures: (\d{1,9}), Errors: (\d{1,9}), Skipped: (\d{1,9})(.*)$`)
	gradleFailRe     = regexp.MustCompile(`^(?:FAILURE:|BUILD FAILED\b|Execution failed for task|There were failing tests)| FAILED$`)
	gradleTaskRe     = regexp.MustCompile(`^> Task :(\S+)(?: (.*))?$`)
	gradlePassedRe   = regexp.MustCompile(`^[\w.$]+ > .+ PASSED$`)
	gradleSkippedRe  = regexp.MustCompile(`^[\w.$]+ > .+ SKIPPED$`)
	gradleSummaryRe  = regexp.MustCompile(`^(\d{1,9}) tests? completed(?:, (\d{1,9}) failed)?(?:, (\d{1,9}) skipped)?$`)
)

func mavenOutcome(text string) (string, string) {
	if clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated"
	}
	okCount, noTests, ambiguous, failed := 0, 0, false, false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(stripANSI(raw), " \t")
		if mavenFailRe.MatchString(line) {
			failed = true
			continue
		}
		msg := mavenPrefixRe.ReplaceAllString(line, "")
		if mavenNoTestsRe.MatchString(msg) {
			noTests++
			continue
		}
		if !strings.HasPrefix(msg, "Tests run:") {
			continue
		}
		m := mavenSurefireRe.FindStringSubmatch(msg)
		if m == nil {
			ambiguous = true
			continue
		}
		total, _ := strconv.Atoi(m[1])
		f, _ := strconv.Atoi(m[2])
		e, _ := strconv.Atoi(m[3])
		sk, _ := strconv.Atoi(m[4])
		suffix := m[5]
		if f > 0 || e > 0 {
			failed = true
			continue
		}
		if sk > total {
			ambiguous = true
			continue
		}
		if strings.HasPrefix(suffix, ", Time elapsed: ") {
			continue // Per-class timing line; wait for aggregate.
		}
		if suffix != "" {
			ambiguous = true
			continue
		}
		if total > sk {
			okCount++
		} else {
			noTests++
		}
	}
	if failed || ambiguous {
		return OutcomeAmbiguous, "Maven output contradicts the recorded success"
	}
	if okCount > 0 {
		return OutcomePass, ""
	}
	if noTests > 0 {
		return OutcomeRanNoTests, "Maven reported no tests executed"
	}
	return OutcomeNotResult, "no Maven Surefire summary line in the output"
}

func gradleOutcome(text, target string) (string, string) {
	if clippedOutput.MatchString(text) {
		return OutcomeAmbiguous, "test output is truncated"
	}
	type taskState struct{ passed, summary bool }
	var cur *taskState
	seen := map[string]bool{}
	okCount, cached, noTests, ambiguous, failed := 0, 0, 0, false, false
	wantTarget := strings.TrimPrefix(target, ":")
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(stripANSI(raw), " \t")
		if strings.HasPrefix(line, "> Task ") {
			cur = nil
			m := gradleTaskRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			taskPath, status := m[1], strings.TrimSpace(m[2])
			if status == "FAILED" {
				failed = true
			}
			matchesTarget := (target == "test" && gradleTargetRe.MatchString(taskPath)) || taskPath == wantTarget
			if !matchesTarget {
				continue
			}
			if seen[taskPath] {
				ambiguous = true
			}
			seen[taskPath] = true
			switch status {
			case "":
				cur = &taskState{}
			case "UP-TO-DATE", "FROM-CACHE":
				cached++
			case "NO-SOURCE", "SKIPPED":
				noTests++
			}
			continue
		}
		if gradleFailRe.MatchString(line) {
			failed = true
			continue
		}
		if cur != nil && gradlePassedRe.MatchString(line) {
			if cur.summary {
				ambiguous = true
			} else {
				cur.passed = true
				okCount++
			}
			continue
		}
		if cur != nil && gradleSkippedRe.MatchString(line) {
			noTests++
			continue
		}
		if m := gradleSummaryRe.FindStringSubmatch(line); m != nil {
			total, _ := strconv.Atoi(m[1])
			f, _ := strconv.Atoi(m[2])
			sk, _ := strconv.Atoi(m[3])
			if f > 0 {
				failed = true
				continue
			}
			if cur == nil {
				continue
			}
			if cur.summary || sk > total || (cur.passed && total == sk) {
				ambiguous = true
				continue
			}
			cur.summary = true
			if total > sk {
				okCount++
			} else {
				noTests++
			}
		}
	}
	if failed || ambiguous {
		return OutcomeAmbiguous, "Gradle output contradicts the recorded success"
	}
	if cached > 0 && okCount == 0 {
		return OutcomePassCached, "Gradle reported cached or up-to-date test tasks"
	}
	if okCount > 0 {
		return OutcomePass, ""
	}
	if noTests > 0 {
		return OutcomeRanNoTests, "Gradle reported skipped or no-source test tasks"
	}
	return OutcomeNotResult, "no Gradle test outcome in the output"
}

func cleanRunnerTarget(p string) string {
	// Keep pytest node IDs (path/to/test.py::TestClass::test_fn) intact.
	if strings.Contains(p, "::") {
		return p
	}
	return cleanPattern(p)
}

// checkResult dispatches outcome parsing to the runner-specific verifier.
func checkResult(c *Check, failed bool, text string, jsonOutput bool) {
	if failed {
		c.Outcome = OutcomeFail
		return
	}
	switch c.Scope.Tool {
	case "go test", "go build", "go vet":
		goResult(c, false, text, jsonOutput)
	case "pytest":
		c.Outcome, c.Reason = pytestOutcome(text)
	case "cargo check", "cargo clippy":
		c.Outcome = OutcomePass
	case "cargo test":
		c.Outcome, c.Reason = cargoTestOutcome(text)
	case "npm", "pnpm", "yarn", "node --test", "vitest", "jest", "playwright":
		c.Outcome, c.Reason = jsTestOutcome(text)
	case "mvn":
		c.Outcome, c.Reason = mavenOutcome(text)
	case "gradle":
		target := "test"
		if len(c.Scope.Packages) > 0 {
			target = c.Scope.Packages[0]
		}
		c.Outcome, c.Reason = gradleOutcome(text, target)
	default:
		c.Outcome, c.Reason = OutcomeAmbiguous, "runner outcome parser not available"
	}
}
