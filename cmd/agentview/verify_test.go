package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const verifyFixture = "../../testdata/verify/a9_fail_then_patch.jsonl"

// A18: without --include-content verify explains why and prints no report.
func TestVerifyRequiresContent(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"verify", "--agent", "codex", "--file", verifyFixture}, &out, &errOut)
	if code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "--include-content") || !strings.Contains(errOut.String(), "transcript content") || regexp.MustCompile(`\b(PRD|R[0-9]+)\b`).MatchString(errOut.String()) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}

func TestVerifyArguments(t *testing.T) {
	for _, test := range []struct {
		args       []string
		code       int
		diagnostic string
	}{
		{[]string{"verify", "--agent", "copilot", "--file", verifyFixture, "--include-content"}, 2, "claude or codex"},
		{[]string{"verify", "--file", verifyFixture, "--include-content"}, 2, "--file"},
		{[]string{"verify", "--agent", "codex", "--file", verifyFixture, "--include-content", "--max-record-bytes", "0"}, 2, "max record bytes"},
		{[]string{"verify", "--agent", "codex", "--file", verifyFixture + ".missing", "--include-content"}, 1, "cannot read source"},
	} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), test.args, &out, &errOut); code != test.code || !strings.Contains(errOut.String(), test.diagnostic) {
			t.Fatalf("%v: code=%d stderr=%s", test.args, code, errOut.String())
		}
	}
}

func TestVerifyReports(t *testing.T) {
	before, err := os.ReadFile(verifyFixture)
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"verify", "--agent", "codex", "--file", verifyFixture, "--include-content", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	var report struct {
		SchemaVersion int  `json:"schema_version"`
		NoCheck       bool `json:"no_check_after_last_edit"`
		Scopes        []struct {
			Status string `json:"status"`
		} `json:"scopes"`
		Limits []string `json:"limits"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.SchemaVersion != 1 || !report.NoCheck || len(report.Scopes) != 1 || report.Scopes[0].Status != "failing_predates_edit_no_rerun" || len(report.Limits) == 0 {
		t.Fatalf("report: %+v", report)
	}
	out.Reset()
	if code := run(context.Background(), []string{"verify", "--agent", "codex", "--file", verifyFixture, "--include-content"}, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	text := out.String()
	if !strings.Contains(text, "failing check predates later edit, no rerun") || !strings.Contains(text, "Unsupported edits and commands are not visible.") {
		t.Fatalf("text report: %s", text)
	}
	// A relative --file is cited by its absolute path; the goldens store it
	// relative to the repository instead (see TestGoldenReports).
	abs, err := filepath.Abs(verifyFixture)
	if err != nil {
		t.Fatal(err)
	}
	if header, _, _ := strings.Cut(text, "\n"); !strings.HasSuffix(header, strconv.QuoteToASCII(abs)) {
		t.Fatalf("header does not cite the absolute path: %s", header)
	}
	after, err := os.ReadFile(verifyFixture)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("verify modified the source")
	}
	out.Reset()
	if code := run(context.Background(), []string{"--help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "agentview verify --agent") || !strings.Contains(out.String(), "--max-record-bytes") {
		t.Fatalf("usage omits verify: %s", out.String())
	}
}

// Records over --max-record-bytes are reported as gaps, not interpreted.
func TestVerifyOversizedRecords(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"verify", "--agent", "codex", "--file", "../../testdata/verify/a1_pass_then_patch.jsonl", "--include-content", "--max-record-bytes", "150", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	var report struct {
		Scopes []json.RawMessage `json:"scopes"`
		Gaps   []struct {
			Type  string `json:"type"`
			Count int    `json:"count"`
		} `json:"gaps"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range report.Gaps {
		found = found || g.Type == "oversized_record" && g.Count > 0
	}
	if !found || report.Scopes == nil || len(report.Scopes) != 0 {
		t.Fatalf("oversized records: %s", out.String())
	}
}

// An empty source still cites its path and agent.
func TestVerifyEmptySource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"verify", "--agent", "claude", "--file", path, "--include-content", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	var report struct {
		Source struct{ Path, Agent string } `json:"source"`
		Anchor struct {
			Kind string `json:"kind"`
			Ref  struct {
				Path string `json:"path"`
			} `json:"ref"`
		} `json:"anchor"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Source.Path != path || report.Source.Agent != "claude" || report.Anchor.Ref.Path != path || report.Anchor.Kind != "end_of_source" {
		t.Fatalf("empty source: %s", out.String())
	}
}

// A19 for the CLI: help, the missing-content explanation and every fixture
// report make no claim that a task is verified, correct, done or fixed.
func TestVerifyNoTaskClaims(t *testing.T) {
	claim := regexp.MustCompile(`(?i)\b(verified|verifies|correct|correctly|done|fixed)\b`)
	var outputs []string
	capture := func(args ...string) {
		var out, errOut bytes.Buffer
		run(context.Background(), args, &out, &errOut)
		outputs = append(outputs, out.String(), errOut.String())
	}
	capture("--help")
	capture("verify", "--help")
	capture("verify", "--agent", "codex", "--file", verifyFixture)
	files, err := filepath.Glob("../../testdata/verify/*.jsonl")
	if err != nil || len(files) == 0 {
		t.Fatalf("fixtures: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		agent := "codex"
		if bytes.Contains(data[:min(len(data), 200)], []byte(`"sessionId"`)) {
			agent = "claude"
		}
		capture("verify", "--agent", agent, "--file", file, "--include-content")
		capture("verify", "--agent", agent, "--file", file, "--include-content", "--json")
	}
	for _, s := range outputs {
		if m := claim.FindString(s); m != "" {
			t.Fatalf("output claims %q: %s", m, s)
		}
	}
}
