package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileKind(t *testing.T) {
	cases := map[string]string{
		".github/workflows/ci.yaml": "workflow",
		".circleci/config.yml":      "workflow",
		".gitlab-ci.yml":            "workflow",
		"Jenkinsfile":               "workflow",
		"Makefile":                  "build",
		"nested/go.mod":             "build",
		"jest.config.json":          "test",
		"nested/pytest.ini":         "test",
		"src/main.go":               "",
		".github/workflows/ci.txt":  "",
	}
	for name, want := range cases {
		if got := FileKind(name); got != want {
			t.Errorf("FileKind(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestScanIncludesPolicyAndExtraFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".github/workflows/ci.yml", "workflow")
	write(".hidden/Makefile", "make")
	write("node_modules/Makefile", "ignored")
	write("src/extra.txt", "extra")
	got, err := Scan(dir, []string{"src/extra.txt", "absent.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got[".github/workflows/ci.yml"]) != "workflow" || string(got[".hidden/Makefile"]) != "make" || string(got["src/extra.txt"]) != "extra" {
		t.Fatalf("unexpected inventory: %#v", got)
	}
	if _, ok := got["node_modules/Makefile"]; ok {
		t.Fatal("included ignored directory")
	}
	if _, ok := got["absent.txt"]; ok {
		t.Fatal("included absent extra")
	}
}

func TestScanRejectsUnsafeExtra(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"../escape", "/absolute", "a\\b", "a/../b", "absent/vendor/test", ".git", ""} {
		if _, err := Scan(dir, []string{p}); err == nil {
			t.Errorf("Scan accepted %q", p)
		}
	}
}

func TestScanRejectsSymlinkCandidates(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("missing.yml", filepath.Join(dir, ".gitlab-ci.yml")); err != nil {
		t.Skip(err)
	}
	if _, err := Scan(dir, nil); err == nil {
		t.Fatal("Scan accepted workflow symlink")
	}
}

func TestScanRejectsSymlinkWorkflowDirectory(t *testing.T) {
	dir := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(dir, ".github")); err != nil {
		t.Skip(err)
	}
	if _, err := Scan(dir, nil); err == nil {
		t.Fatal("Scan accepted symlink workflow directory")
	}
}

func TestScanRejectsExtraSymlinkAndDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	for _, p := range []string{"folder", "link"} {
		if _, err := Scan(dir, []string{p}); err == nil {
			t.Errorf("Scan accepted extra %q", p)
		}
	}
}

func TestScanEnforcesLimits(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i <= maxFiles; i++ {
		name := filepath.Join(dir, fmt.Sprintf("f-%03d", i))
		if err := os.WriteFile(name, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	extra := make([]string, 0, maxFiles+1)
	for i := 0; i <= maxFiles; i++ {
		extra = append(extra, fmt.Sprintf("f-%03d", i))
	}
	if _, err := Scan(dir, extra); err == nil {
		t.Fatal("Scan did not enforce file count limit")
	}
}

func TestScanEnforcesPerFileLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(strings.Repeat("x", maxFileBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(dir, nil); err == nil {
		t.Fatal("Scan did not enforce file size limit")
	}
}
