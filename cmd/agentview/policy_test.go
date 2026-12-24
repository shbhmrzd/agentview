package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyCLI(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write := func(root, name, data string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"policy", "--baseline", a, "--candidate", b}
	invoke := func(code int, extra ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		actual := run(context.Background(), append(args, extra...), &out, &errs)
		if actual != code || (code == 1 || code == 2) && out.Len() > 0 || (code == 0 || code == 3) && errs.Len() > 0 {
			t.Fatalf("got %d, want %d: %s %s", actual, code, out.String(), errs.String())
		}
		return out.String() + errs.String()
	}
	invoke(0, "--help")
	invoke(3, "--require-match")
	for _, dir := range []string{a, b} {
		write(dir, "Makefile", "test")
	}
	invoke(0, "--require-match")
	write(b, "private.sh", "private body")
	invoke(0, "--require-match")
	s := invoke(3, "--require-match", "--path", "private.sh", "--json")
	if !json.Valid([]byte(s)) || strings.Contains(s, "private") || !strings.Contains(s, "policy_files_changed") {
		t.Fatal(s)
	}
	s = invoke(0, "--path", "private.sh", "--include-content")
	if !strings.Contains(s, "private.sh") || strings.Contains(s, "private body") {
		t.Fatal(s)
	}
	invoke(3, "--path", "missing", "--require-match")
	invoke(1, "--path", "../private")
	for _, extra := range [][]string{{"--receipt", "p"}, {"--revision", "p"}, {"--baseline", "p"}, {"--unknown"}, {"extra"}, {"--contract", "p", "--receipt", "p"}} {
		invoke(2, extra...)
	}
	if strings.Contains(invoke(1, "--contract", filepath.Join(b, "private.sh")), "private") {
		t.Fatal("leaked input")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if run(ctx, args, &bytes.Buffer{}, &bytes.Buffer{}) != 1 {
		t.Fatal("cancelled scan passed")
	}
}
