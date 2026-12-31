package verify

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// TestEvidence is a content-free projection of an opted-in shell record.
// Requests identify the runner; paired results also carry summary counts.
// Neither is a verdict: callers must still validate pairing and native status.
type TestEvidence struct {
	Runner   string `json:"runner"`
	OK       int    `json:"ok,omitempty"`
	NoTests  int    `json:"noTests,omitempty"`
	Failed   int    `json:"failed,omitempty"`
	Conflict bool   `json:"conflict,omitempty"`
}

var literalCargo = regexp.MustCompile(`^cargo test(?: [a-zA-Z0-9_./:=,+-]+)*$`)

// RecordedTestEvidence shares the CLI's Cargo parser with frozen histories.
// Other runners continue to use their existing dashboard parsers.
func RecordedTestEvidence(e *observe.Event) *TestEvidence {
	if !e.ContentCaptured || e.ContentClipped || e.PartialRecord || e.Inherited || len(e.Content) > 65536 {
		return nil
	}
	key := "cmd"
	switch {
	case e.Agent == "claude" && e.ToolName == "Bash":
		key = "command"
	case e.Agent == "codex" && baseName(e.ToolName) == "exec_command":
	default:
		return nil
	}
	req := e
	if e.Kind == "tool.result" {
		if e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil {
			return nil
		}
		req = e.Call.Request
	}
	if req.Kind != "tool.requested" || !req.ContentCaptured || req.ContentClipped ||
		len(req.Content) > 4096 || !strings.Contains(req.Content, "cargo") {
		return nil
	}
	input := uniqueObject(req.Content)
	var cmd string
	if json.Unmarshal(input[key], &cmd) != nil || len(cmd) > 512 || !literalCargo.MatchString(cmd) {
		return nil
	}
	c := classify(cmd, "")
	if !c.strict || c.scope.Tool != "cargo test" {
		return nil
	}
	if e.Kind == "tool.requested" {
		return &TestEvidence{Runner: "Cargo"}
	}
	text := resultText(e.Content)
	if clippedOutput.MatchString(text) {
		return nil
	}
	if e.Agent == "codex" && e.Outcome != nil && e.Outcome.Status == "success" && !consistentProcessEnvelope(e.Content) {
		return nil
	}
	if e.Agent == "claude" {
		for _, marker := range claudeNotResult {
			if strings.Contains(text, marker) {
				return nil
			}
		}
	}
	lines := cargoTestLines(text)
	return &lines
}
