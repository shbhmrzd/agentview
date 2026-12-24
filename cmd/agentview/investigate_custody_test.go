package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvestigateCustody(t *testing.T) {
	trust, key := publisherKey(t)
	history := publishTest(t, 0, key, publishArgs(trust, "published")...)
	path := filepath.Join(t.TempDir(), "test.jsonl")
	if err := os.WriteFile(path, history, 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.TrimSpace(string(publishTest(t, 0, nil, "checkpoint", "--trust", trust, "--chain", path)))
	opts := []string{"--chain", path, "--trust", trust, "--checkpoint", pin}
	args := append(invArgs(), opts...)
	output := invokeInvestigation(t, 0, append(args, "--require-match", "--json")...)
	for _, want := range []string{`"provenance":"supplied_signed"`, `"status":"verified"`, `"last_action":"published"`} {
		if !strings.Contains(output, want) {
			t.Fatal(output)
		}
	}
	for _, secret := range []string{pin, "demo-17", "entries", "recorded_at", "signer\"", "signature", "SELECT", "private"} {
		if strings.Contains(output, secret) {
			t.Fatal("private custody detail")
		}
	}
	summary := invokeInvestigation(t, 0, append(args, "--include-content")...)
	if !strings.Contains(summary, "Custody verified") || !strings.Contains(summary, pin) || strings.Contains(summary, "unauthenticated") {
		t.Fatal(summary)
	}
	other, _ := publisherKey(t)
	invalid := append([]string(nil), args...)
	invalid[len(invalid)-3] = other
	invokeInvestigation(t, 1, invalid...)
	invalid = append([]string(nil), args...)
	invalid[len(invalid)-1] = strings.Repeat("0", 64)
	invokeInvestigation(t, 1, invalid...)
	// Even harmless whitespace in a parsed receipt changes the signed bytes.
	receipt, err := os.ReadFile(invDir + "receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "receipt.json")
	if err := os.WriteFile(copyPath, append(receipt, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	invalid = append([]string(nil), args...)
	invalid[6] = copyPath
	invokeInvestigation(t, 1, invalid...)
	invalid[6] = args[6]
	invalid[8] = invDir + "query.sql"
	invokeInvestigation(t, 1, invalid...)
	for _, extra := range [][]string{opts[:2], opts[2:4], opts[4:], opts[2:], append(append([]string(nil), opts...), "--checkpoint", pin)} {
		invokeInvestigation(t, 2, append(invArgs(), extra...)...)
	}
	invokeInvestigation(t, 2, append(invArgs()[:5:5], opts...)...)
	invokeInvestigation(t, 2, append(append(invArgs()[:5:5], "--collect", "https://example.invalid", "--run-id", "demo-17"), opts...)...)
	invokeInvestigation(t, 2, append([]string{"investigate", "--fingerprints", "--query", "unused"}, opts...)...)
	if err := os.WriteFile(path, bytes.Replace(history, []byte("published"), []byte("received"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	invokeInvestigation(t, 1, append(args, "--json")...)
}
