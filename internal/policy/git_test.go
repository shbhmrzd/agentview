package policy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestScanGitRefDetectsPolicyDriftAgainstBase(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")

	wfDir := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0755); err != nil {
		t.Fatal(err)
	}
	baseWF := "name: CI\non: [push]\npermissions:\n  contents: read\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: go test ./...\n"
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte(baseWF), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"demo","scripts":{"test":"vitest run"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	baseOID := runGit(t, dir, "rev-parse", "HEAD")

	// Modify workflow & package.json in working tree without committing.
	candWF := "name: CI\non: [push]\npermissions:\n  contents: write\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: go test ./pkg/one\n"
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte(candWF), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"demo","scripts":{"test":"echo ok"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	baseFiles, err := ScanGitRef(context.Background(), dir, baseOID)
	if err != nil {
		t.Fatalf("ScanGitRef: %v", err)
	}
	if _, ok := baseFiles["main.go"]; ok {
		t.Fatalf("non-policy file main.go should not be included")
	}
	if len(baseFiles) != 2 {
		t.Fatalf("expected 2 baseline policy files, got %d: %v", len(baseFiles), baseFiles)
	}

	candFiles, err := Scan(dir, nil)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	report := Compare(baseFiles, candFiles, nil, true)
	if report.Verdict != "review_required" {
		t.Fatalf("expected review_required, got %s", report.Verdict)
	}
	if len(report.Changes) != 2 {
		t.Fatalf("expected 2 policy changes, got %d: %+v", len(report.Changes), report.Changes)
	}
	if !slices.Contains(report.Issues, "policy_files_changed") {
		t.Fatalf("expected policy_files_changed issue, got %v", report.Issues)
	}
}
