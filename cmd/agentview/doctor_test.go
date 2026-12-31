package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestCodexHidesSpawnMetadataSemver(t *testing.T) {
	cases := []struct {
		ver  string
		want bool
	}{
		{"0.136.9", false},
		{"0.137.0", true},
		{"0.153.4", true},
		{"v0.149.0-beta.1", true},
		{"1.0.0", true},
		{"", false},
		{"dev", false},
	}
	for _, tc := range cases {
		if got := observe.CodexHidesSpawnMetadata(tc.ver); got != tc.want {
			t.Errorf("CodexHidesSpawnMetadata(%q) = %v, want %v", tc.ver, got, tc.want)
		}
	}
}

func TestDoctorDetectsCodexLineageDriftAndParseCoverage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "31")
	if err := os.MkdirAll(codexDir, 0755); err != nil {
		t.Fatal(err)
	}
	rollout := strings.Join([]string{
		`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"s-drift","cwd":"/repo","cli_version":"0.153.4"}}`,
		`{"timestamp":"2026-12-31T10:00:01Z","type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"sp1","arguments":"{\"message\":\"review\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:02Z","type":"brand_new_record","payload":{"type":"unknown_event"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(codexDir, "rollout-drift.jsonl"), []byte(rollout), 0600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"doctor", "--sample", "3", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, errOut.String())
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid doctor json: %v\n%s", err, out.String())
	}
	if report.Kind != "doctor_report" || report.SchemaVersion != 1 {
		t.Fatalf("unexpected header: %+v", report)
	}
	var codex *doctorProviderInfo
	for i := range report.Providers {
		if report.Providers[i].Agent == "codex" {
			codex = &report.Providers[i]
		}
	}
	if codex == nil || codex.FilesFound != 1 || codex.SampledFiles != 1 {
		t.Fatalf("unexpected codex stats: %+v", codex)
	}
	if len(codex.CLIVersions) != 1 || codex.CLIVersions[0] != "0.153.4" {
		t.Fatalf("expected cli_version 0.153.4, got %v", codex.CLIVersions)
	}
	if codex.UnsupportedRecords != 1 {
		t.Fatalf("expected 1 unsupported record, got %d", codex.UnsupportedRecords)
	}
	if !strings.Contains(codex.LineageWarning, "0.153.4") {
		t.Fatalf("expected Codex lineage drift warning, got %q", codex.LineageWarning)
	}

	// Verify text mode renders cleanly.
	out.Reset()
	code = run(context.Background(), []string{"doctor", "--sample", "3"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("doctor text exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "AgentView Doctor") || !strings.Contains(out.String(), "0.153.4") {
		t.Fatalf("unexpected text output:\n%s", out.String())
	}
}
