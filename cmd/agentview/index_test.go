package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func invokeIndex(t *testing.T, want int, store string, command string, args ...string) []byte {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := append([]string{command, "--store", store}, args...)
	if code := run(t.Context(), cmd, &stdout, &stderr); code != want {
		t.Fatalf("command %q returned %d, want %d: %s %s", command, code, want, stderr.String(), stdout.String())
	}
	return stdout.Bytes()
}

func TestIndexAndSearchAcrossRestarts(t *testing.T) {
	tmp := t.TempDir()
	store := filepath.Join(tmp, "private")
	sessions := filepath.Join(tmp, "sessions")
	if err := os.Mkdir(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../testdata/claude.synthetic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	one := filepath.Join(sessions, "one.jsonl")
	if err := os.WriteFile(one, data, 0600); err != nil {
		t.Fatal(err)
	}
	two := filepath.Join(sessions, "two.jsonl")
	another := bytes.ReplaceAll(data, []byte("claude-example"), []byte("another-session"))
	if err := os.WriteFile(two, another, 0600); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		raw := invokeIndex(t, 0, store, "index", "--agent", "claude", "--dir", sessions)
		if bytes.Count(raw, []byte("\n")) != 2 || pass == 1 && bytes.Count(raw, []byte(`"indexed":0`)) != 2 {
			t.Fatalf("pass %d results %s", pass, raw)
		}
	}
	alias := filepath.Join(tmp, "alias")
	if err := os.Symlink(sessions, alias); err != nil {
		t.Fatal(err)
	}
	if raw := invokeIndex(t, 0, store, "index", "--agent", "claude", "--file", filepath.Join(alias, "one.jsonl")); !bytes.Contains(raw, []byte(`"indexed":0`)) {
		t.Fatal("file and directory path aliases created duplicate entries")
	}
	query := func() searchResult {
		t.Helper()
		raw := invokeIndex(t, 0, store, "search", "--failures", "--context", "1", "--verify", "--tool", "Bash")
		for _, rawInput := range []string{"Investigate", "TestSessionExpiry", "go test ./...", "call-1"} {
			if bytes.Contains(raw, []byte(rawInput)) {
				t.Fatal("unapproved source data in result")
			}
		}
		var result searchResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := query()
	if result.Coverage.Sources != 2 || len(result.Matches) != 2 || result.Matches[0].SessionKey == result.Matches[1].SessionKey {
		t.Fatalf("cross-session search: %+v", result)
	}
	for _, m := range result.Matches {
		if m.Kind != "tool.result" || m.Request == nil || len(m.Context) < 2 || m.Context[0].Kind != "tool.requested" || m.Verification != "prefix_matches" {
			t.Fatalf("missing evidence %+v", m)
		}
	}
	if err := os.Remove(one); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(two, bytes.ReplaceAll(another, []byte("Investigate"), []byte("INVESTIGATE")), 0600); err != nil {
		t.Fatal(err)
	}
	result = query()
	if len(result.Matches) != 2 || result.Coverage.Unavailable != 1 {
		t.Fatal("lost retained metadata")
	}
	for _, m := range result.Matches {
		if filepath.Base(m.Path) == "one.jsonl" && m.Verification != "unavailable" || filepath.Base(m.Path) == "two.jsonl" && m.Verification != "changed" {
			t.Fatalf("verification: %+v", m)
		}
	}
	invokeIndex(t, 0, store, "index", "--clear")
	if result := query(); len(result.Matches) != 0 || result.Coverage.Sources != 0 {
		t.Fatal("clear left searchable metadata")
	}
	if _, err := os.Stat(two); err != nil {
		t.Fatal(err)
	}
}

func TestIndexRejectsAmbiguousInputs(t *testing.T) {
	store := filepath.Join(t.TempDir(), "unused")
	invokeIndex(t, 2, store, "index", "--agent", "rovo", "--file", "a.json")
	invokeIndex(t, 2, store, "index", "--agent", "claude", "--file", "a", "--clear")
	invokeIndex(t, 2, store, "search", "--limit", "501")
	invokeIndex(t, 2, store, "search", "--context", "-1")
	invokeIndex(t, 2, store, "search", "--since", "invalid")
	invokeIndex(t, 2, store, "search", "--failures", "--command", "make ci")
	invokeIndex(t, 2, store, "search", "--include-content", "--command", "make ci")
	invokeIndex(t, 2, store, "search", "--failures", "--include-content")
	invokeIndex(t, 2, store, "search", "--failures", "--include-content", "--command=")
	invokeIndex(t, 2, store, "search", "--failures", "--include-content", "--command", "make ci", "--archived")
	invokeIndex(t, 2, store, "search", "--failures", "--include-content", "--command", "make ci", "--agent", "copilot")
	invokeIndex(t, 2, store, "search", "--failures", "--include-content", "--command", "make ci", "--kind", "message.user")
	invokeIndex(t, 1, store, "search")
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatal("created a store on invalid input")
	}
}

func TestDefaultIndexIsExplicit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := filepath.Join(home, ".agentview-index")
	check := func(want int, args ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		if code := run(t.Context(), args, &out, &diag); code != want || out.Len() != 0 || diag.Len() == 0 {
			t.Fatalf("%q: exit %d, stdout %q stderr %q", args, code, &out, &diag)
		}
	}
	check(2, "search")
	check(2, "index", "--clear")
	check(2, "search", "--default-store=false")
	check(2, "index", "--default-store", "--agent", "claude")
	check(2, "index", "--default-store", "--clear", "--store=")
	check(2, "index", "--default-store", "--clear", "--store", store)
	check(2, "search", "--store", "--default-store")
	check(2, "search", "--default-store", "--limit", "0")
	check(1, "search", "--default-store")
	check(1, "index", "--default-store", "--clear")
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatal("missing, invalid, search or clear input created the store")
	}
	for _, value := range []string{"", "relative", filepath.Join(home, "not-created")} {
		t.Setenv("HOME", value)
		check(1, "index", "--default-store", "--agent", "claude", "--file", "../../testdata/claude.synthetic.jsonl")
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal("invalid home created a directory")
	}
}

func TestDefaultIndexRefusesUnsafeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	parent := filepath.Join(home, ".agentview-index")
	check := func() {
		t.Helper()
		var out, diag bytes.Buffer
		code := run(t.Context(), []string{"index", "--default-store", "--agent", "claude", "--file", "../../testdata/claude.synthetic.jsonl"}, &out, &diag)
		if code != 1 || out.Len() != 0 {
			t.Fatalf("unsafe store accepted: %d, %q", code, &diag)
		}
		if _, err := os.Stat(filepath.Join(parent, "index.sqlite")); !os.IsNotExist(err) {
			t.Fatal("wrote into unsafe directory")
		}
	}
	if err := os.Symlink(t.TempDir(), parent); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	check()
}
