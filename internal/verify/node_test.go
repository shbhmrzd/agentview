package verify

import (
	"strings"
	"testing"
)

func TestNodeReporterEvidence(t *testing.T) {
	const skipped = "TAP version 13\nok 1 - cart # SKIP\n1..1\n# tests 1\n# suites 0\n# pass 0\n# fail 0\n# cancelled 0\n# skipped 1\n# todo 0\n# duration_ms 4.2\n"
	const mixed = "ok 1 - cart\nok 2 - pricing # TODO\n1..2\n# tests 2\n# suites 0\n# pass 1\n# fail 0\n# cancelled 0\n# skipped 0\n# todo 1\n"
	for _, tc := range []struct {
		name, output, want string
	}{
		{"skipped", skipped, OutcomeRanNoTests},
		{"todo", strings.NewReplacer("SKIP", "TODO", "skipped 1", "skipped 0", "todo 0", "todo 1").Replace(skipped), OutcomeRanNoTests},
		{"empty", "# tests 0\n# pass 0\n# fail 0", OutcomeRanNoTests},
		{"spec skipped", strings.ReplaceAll(skipped[strings.Index(skipped, "# tests"):], "# ", "ℹ "), OutcomeRanNoTests},
		{"one ran", mixed, OutcomePass},
		{"script with CRLF", "> cart@1.0 test\n> node --test\n" + strings.ReplaceAll(mixed, "\n", "\r\n"), OutcomePass},
		{"compact spec", "ℹ tests 3\nℹ pass 3\nℹ fail 0", OutcomePass},
		{"nonzero cancellation", "ℹ tests 2\nℹ pass 1\nℹ fail 0\nℹ cancelled 1", OutcomeAmbiguous},
		{"invalid count", strings.Replace(mixed, "# pass 1", "# pass 1x", 1), OutcomeAmbiguous},
		{"test name resembles another reporter", "ok 1 - 2 passed (1s) # SKIP", OutcomeNotResult},
		{"bare test line", "ok 1 - cart # SKIP", OutcomeNotResult},
		{"partial TAP", "TAP version 13\nok 1 - cart\n# tests 1\n# pass 1", OutcomeNotResult},
		{"missing final counts", strings.Split(mixed, "# cancelled")[0], OutcomeNotResult},
		{"bad total", strings.Replace(mixed, "# tests 2", "# tests 3", 1), OutcomeAmbiguous},
		{"cancelled", strings.Replace(mixed, "# cancelled 0", "# cancelled 1", 1), OutcomeAmbiguous},
		{"failed", strings.Replace(mixed, "# fail 0", "# fail 1", 1), OutcomeAmbiguous},
		{"duplicate", mixed + skipped, OutcomeAmbiguous},
		{"mixed formats", strings.Replace(mixed, "# pass", "ℹ pass", 1), OutcomeAmbiguous},
		{"bail out", mixed + "Bail out! interrupted\n", OutcomeAmbiguous},
		{"clipped", mixed + "Output truncated", OutcomeAmbiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tool := range []string{"node --test", "npm test", "pnpm test", "yarn test"} {
				c := Check{Scope: Scope{Tool: tool}}
				applyCheckResult(&c, false, tc.output, false)
				if c.Outcome != tc.want {
					t.Errorf("%s: got %s (%s), want %s", tool, c.Outcome, c.Reason, tc.want)
				}
			}
		})
	}
	c := Check{Scope: Scope{Tool: "node --test"}}
	applyCheckResult(&c, true, mixed, false)
	if c.Outcome != OutcomeFail {
		t.Fatal("passing counts overrode native failure")
	}
	c = Check{Scope: Scope{Tool: "npm test"}}
	applyCheckResult(&c, false, "ok ready\nTests: 10 passed, 10 total", false)
	if c.Outcome != OutcomePass {
		t.Fatal("unrelated log text hid a passing Jest summary")
	}
}
