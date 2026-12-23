package main

import (
	"strings"
	"testing"
)

func TestInvestigateTranscript(t *testing.T) {
	opts := []string{"--agent", "codex", "--file", invDir + "session.jsonl", "--session", "demo-investigation", "--request", "2", "--tool", "run_query", "--require-match"}
	s := invokeInvestigation(t, 0, append(invArgs(), opts...)...)
	if !strings.Contains(s, "Transcript request 2 · matched") || strings.Contains(s, "demo-") || strings.Contains(s, "SELECT") {
		t.Fatal(s)
	}
	opts[9] = "other"
	s = invokeInvestigation(t, 3, append(append(invArgs(), opts...), "--json")...)
	if !strings.Contains(s, `"verdict":"consistent"`) || !strings.Contains(s, `"status":"tool_mismatch"`) || strings.Contains(s, "demo-") {
		t.Fatal(s)
	}
	invokeInvestigation(t, 2, append(invArgs(), opts[:8]...)...)
	invokeInvestigation(t, 2, append(invArgs()[:5], opts...)...)
	invokeInvestigation(t, 2, append(append(invArgs(), opts...), "--request", "2")...)
	opts[7] = "0"
	invokeInvestigation(t, 2, append(invArgs(), opts...)...)
}
