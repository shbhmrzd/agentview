package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const invDir = "../../examples/investigation/"

func invArgs() []string {
	return []string{"investigate", "--plan", invDir + "plan.json", "--query", invDir + "query.sql", "--receipt", invDir + "receipt.json", "--result", invDir + "result.csv"}
}
func invokeInvestigation(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, errs bytes.Buffer
	rc := run(context.Background(), args, &out, &errs)
	if rc != want || (rc == 1 || rc == 2) && out.Len() != 0 || (rc == 0 || rc == 3) && errs.Len() != 0 {
		t.Fatalf("got %d wanted %d: %s %s", rc, want, out.String(), errs.String())
	}
	return out.String() + errs.String()
}
func TestInvestigateCLI(t *testing.T) {
	for _, format := range [][]string{{}, {"--json"}} {
		s := invokeInvestigation(t, 0, append(invArgs(), append(format, "--require-match")...)...)
		if !strings.Contains(s, "consistent") {
			t.Fatal(s)
		}
		for _, v := range []string{"read-only-analyst", "demo-17", "SELECT", "2026-04", "snapshot-", "rejected", "demo-investigation", "example-engine"} {
			if strings.Contains(s, v) {
				t.Fatal("metadata leak")
			}
		}
	}
	a := invArgs()
	a[6] = invDir + "short-window.json"
	if s := invokeInvestigation(t, 3, append(a, "--require-match", "--json")...); !strings.Contains(s, "window_mismatch") {
		t.Fatal(s)
	}
	if s := invokeInvestigation(t, 0, append(a, "--include-content")...); !strings.Contains(s, "23:00:00") || strings.Contains(s, "SELECT") {
		t.Fatal(s)
	}
	if s := invokeInvestigation(t, 0, a[:5]...); !strings.Contains(s, "missing receipt") {
		t.Fatal(s)
	}
	if s := invokeInvestigation(t, 0, "investigate", "--fingerprints", "--query", a[4], "--result", a[8]); strings.Count(s, "_sha256 ") != 2 || strings.Contains(s, "SELECT") {
		t.Fatal(s)
	}
	for _, extra := range [][]string{{"--plan", "other"}, {"--fingerprints"}, {"unexpected"}, {"--result", "other"}, {"--bogus"}} {
		invokeInvestigation(t, 2, append(invArgs(), extra...)...)
	}
	if s := invokeInvestigation(t, 0, "investigate", "--help"); !strings.Contains(s, "--require-match") {
		t.Fatal(s)
	}
}
func TestInvestigateReadGuards(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "very-private")
	if err := os.WriteFile(f, []byte("SELECT"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := evidenceFile(f, "query", 5); err == nil {
		t.Fatal("oversize")
	}
	link := f + "-link"
	if err := os.Symlink(f, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, path := range []string{link, dir, f + "-absent"} {
		a := invArgs()
		a[4] = path
		if s := invokeInvestigation(t, 1, a...); strings.Contains(s, path) {
			t.Fatal("path leaked")
		}
	}
}
