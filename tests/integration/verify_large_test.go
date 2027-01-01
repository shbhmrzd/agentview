//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const largeTimeline = "../../tests/browser/fixtures/timeline/"

// Keep the original failure, two native launches and one exact return. Put
// bulky inspection output before the passing rerun and a new edit after it.
func largeScenario(t testing.TB, mib int) (string, int64) {
	t.Helper()
	raw, err := os.ReadFile(largeTimeline + "rollout-cart.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	path := filepath.Join(t.TempDir(), "rollout-large.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	write := func(data []byte) {
		t.Helper()
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	write(bytes.Join(lines[:13], nil))
	padding := payloadCanary + strings.Repeat("x", 256<<10)
	for i := 0; i < mib*4; i++ {
		write([]byte(fmt.Sprintf(`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"inspect-%d","arguments":"{\"cmd\":\"cat build.log\"}"}}`+"\n", i)))
		write([]byte(fmt.Sprintf(`{"type":"response_item","payload":{"type":"function_call_output","call_id":"inspect-%d","output":{"exit_code":0,"output":"%s"}}}`+"\n", i, padding)))
	}
	write(bytes.Join(lines[13:15], nil))
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	write(bytes.ReplaceAll(bytes.Join(lines[11:13], nil), []byte(`"edit"`), []byte(`"late-edit"`)))
	write(bytes.Join(lines[15:], nil))
	return path, info.Size()
}

func runLargeScenario(t testing.TB, path string, edit int64) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, "verify", "--agent", "codex", "--file", path,
		"--related", largeTimeline+"rollout-tests.jsonl", "--related", largeTimeline+"rollout-pricing.jsonl",
		"--large-summary", "--include-content", "--json")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("large summary: %v %s", err, out)
	}
	for _, secret := range []string{payloadCanary, "build.log", "TestFreeDelivery", "/demo", "FINAL_ANSWER", "late-edit", path} {
		if bytes.Contains(out, []byte(secret)) {
			t.Fatal("private data in summary")
		}
	}
	type summary struct {
		LastEdit int64 `json:"last_edit_offset"`
		Scopes   []struct {
			Status  string
			Request int64 `json:"request_offset"`
		}
	}
	var report struct {
		Parent      summary
		Related     []summary
		Delegations []struct{ Status string }
	}
	if err := json.Unmarshal(out, &report); err != nil || report.Parent.LastEdit != edit || len(report.Parent.Scopes) != 1 ||
		report.Parent.Scopes[0].Request >= edit || report.Parent.Scopes[0].Status != "passing_predates_edit" ||
		len(report.Related) != 2 || len(report.Related[0].Scopes) != 1 || report.Related[0].Scopes[0].Status != "failing_latest" ||
		len(report.Delegations) != 2 || report.Delegations[0].Status != "returned" || report.Delegations[1].Status != "acknowledged" {
		t.Fatalf("lost late edit or worker evidence: %s", out)
	}
	rss := cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
	if runtime.GOOS == "linux" {
		rss *= 1024
	}
	return rss
}

func TestLargeVerificationProcess(t *testing.T) {
	path, edit := largeScenario(t, 5)
	runLargeScenario(t, path, edit)
}

// Measure the real CLI child, not the Go compiler or fixture generator.
func BenchmarkLargeVerification(b *testing.B) {
	for _, mib := range []int{8, 112} {
		b.Run(fmt.Sprintf("%dMiB", mib), func(b *testing.B) {
			path, edit := largeScenario(b, mib)
			if edit < int64(mib)<<20 {
				b.Fatal("edit did not follow the generated payload")
			}
			b.SetBytes(edit)
			var peak int64
			for b.Loop() {
				peak = max(peak, runLargeScenario(b, path, edit))
			}
			b.ReportMetric(float64(peak)/(1<<20), "MiB-peak-RSS")
		})
	}
}
