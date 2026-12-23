package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const actionDemo = "../../examples/audit/actions/"

func actionArgs() []string {
	return []string{"--reconstruct", "--agent", "codex", "--session", "review-root", "--file", actionDemo + "root.jsonl", "--related", actionDemo + "child.jsonl", "--evidence", actionDemo + "scope.json"}
}

func TestAuditOperationsCLI(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		var out, errs bytes.Buffer
		args := actionArgs()
		if format == "json" {
			args = append(args, "--json")
		}
		if runAudit(context.Background(), args, &out, &errs) != 0 {
			t.Fatal(errs.String())
		}
		s := out.String()
		for _, needle := range []string{"github.pr.view", "github.pr.merge", "within scope", "outside scope", "operation not listed"} {
			if !strings.Contains(strings.ReplaceAll(s, "_", " "), needle) {
				t.Fatalf("missing %s: %s", needle, s)
			}
		}
		for _, private := range []string{"shbhmrzd", "exec_command", "21fbba7", "gh pr"} {
			if strings.Contains(s, private) {
				t.Fatal("leaked raw input")
			}
		}
	}
}
