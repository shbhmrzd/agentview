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

func TestCompareCLI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	left := write("private-old.xml", `<testsuite name="private-suite"><testcase name="private-test"><failure>private-output</failure></testcase></testsuite>`)
	right := write("private-new.xml", `<testsuite name="private-suite"><testcase name="private-test"><skipped/></testcase></testsuite>`)
	args := []string{"compare", "--format", "junit", "--baseline", left, "--candidate", right}
	invoke := func(code int, a ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		got := run(context.Background(), a, &out, &errs)
		if got != code || (code == 1 || code == 2) && out.Len() > 0 || (code == 0 || code == 3) && errs.Len() > 0 {
			t.Fatalf("want %d got %d: %s %s", code, got, out.String(), errs.String())
		}
		return out.String() + errs.String()
	}
	for _, extra := range [][]string{nil, {"--json"}} {
		s := invoke(0, append(args, extra...)...)
		if strings.Contains(s, "private") || !strings.Contains(strings.ReplaceAll(s, "_", " "), "failure skipped") {
			t.Fatal(s)
		}
	}
	data := invoke(3, append(args, "--json", "--require-match", "--include-content")...)
	if !json.Valid([]byte(data)) || !strings.Contains(data, "private-test") || strings.Contains(data, "private-output") {
		t.Fatal(data)
	}
	for _, extra := range [][]string{{"--baseline", "other"}, {"--format", "other"}, {"--baseline-source", "test"}, {"--bad"}, {"extra"}} {
		invoke(2, append(args, extra...)...)
	}
	invoke(0, "compare", "--help")
	write("private-new.xml", `<testsuite name="private-suite"><testcase name="private-test"/></testsuite>`)
	s := invoke(0, append(args, "--require-match")...)
	if !strings.Contains(s, "failure now passing") {
		t.Fatal(s)
	}
	old := write("old.go", "package p\nimport \"testing\"\nfunc TestPrivate(t *testing.T){ t.Fail() }")
	newFile := write("new.go", "package p\nimport \"testing\"\nfunc TestPrivate(t *testing.T){ t.Skip() }")
	withSource := append(args, "--baseline-source", old, "--candidate-source", newFile, "--require-match")
	s = invoke(3, withSource...)
	if strings.Contains(s, "TestPrivate") || !strings.Contains(s, "fewer failure checks") || !strings.Contains(s, "added skip call") {
		t.Fatal(s)
	}
	s = invoke(3, append(withSource, "--json", "--include-content")...)
	if !strings.Contains(s, "TestPrivate") {
		t.Fatal(s)
	}
	write("private-new.xml", "private-invalid")
	if strings.Contains(invoke(1, args...), "private") {
		t.Fatal("private error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if run(ctx, args, &bytes.Buffer{}, &bytes.Buffer{}) != 1 {
		t.Fatal("cancellation passed")
	}
}
