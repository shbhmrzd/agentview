package localcheck

import (
	"regexp"
	"strconv"
	"strings"
)

// Summary records only what the repository's reporters printed. The make
// target redirects test reports to files, so its marker supplies no count.
// The zero value means missing, inconsistent or unsupported evidence.
type Summary struct {
	CICompleted bool
	Passed      int
}

const ciMarker = "CI passed. Reports: test-results/{unit,integration}.jsonl, coverage.txt, fuzz.txt"

var (
	browserStart = regexp.MustCompile(`^Running ([1-9][0-9]{0,8}) tests? using [1-9][0-9]* workers?$`)
	browserEnd   = regexp.MustCompile(`^([1-9][0-9]{0,8}) passed \([0-9]+(?:\.[0-9]+)?(?:ms|s|m|h)\)$`)
	conflict     = regexp.MustCompile(`(?im)^\s*(?:FAIL\b|--- FAIL:|Error:|[0-9]+ (?:failed|skipped|flaky|interrupted|did not run|timed out)\b|No tests found\b)`)
)

func summarize(scope Scope, stdout, stderr string) Summary {
	if conflict.MatchString(stdout) || conflict.MatchString(stderr) ||
		strings.Contains(stderr, " passed") || strings.Contains(stdout, "\x1b") {
		return Summary{}
	}
	text := strings.TrimSpace(stdout)
	last := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
	if scope == CI {
		return Summary{CICompleted: last == ciMarker && strings.Count(text, ciMarker) == 1}
	}
	end := browserEnd.FindStringSubmatch(last)
	if scope != Browser || end == nil || strings.Count(text, " passed") != 1 {
		return Summary{}
	}
	var total string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Running ") {
			match := browserStart.FindStringSubmatch(line)
			if match == nil || total != "" {
				return Summary{}
			}
			total = match[1]
		}
	}
	if total != end[1] {
		return Summary{}
	}
	n, _ := strconv.Atoi(total)
	return Summary{Passed: n}
}
