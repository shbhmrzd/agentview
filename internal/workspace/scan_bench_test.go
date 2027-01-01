//go:build darwin || linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

type timedGit struct {
	gitClient
	mu    sync.Mutex
	calls map[string]int
	spent map[string]time.Duration
}

func (g *timedGit) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	start := time.Now()
	out, err := g.gitClient.run(ctx, dir, args...)
	elapsed := time.Since(start)
	g.mu.Lock()
	g.calls[args[0]]++
	g.spent[args[0]] += elapsed
	g.mu.Unlock()
	return out, err
}

// Run with -run '^$' -bench BenchmarkScan33 -benchtime=20x -count=1.
// First scan means a new repository, not a flushed OS disk cache. Per-command
// times include process launch and overlap across workers; they are not wall time.
func BenchmarkScan33(b *testing.B) {
	for _, files := range []int{1, 1000} {
		b.Run(fmt.Sprintf("files_%d", files), func(b *testing.B) {
			// Use the actual executable rather than timing the fixture's shell wrapper.
			path, err := exec.LookPath("git")
			if err != nil || !filepath.IsAbs(path) {
				b.Fatal("need an absolute Git executable")
			}
			root := repo(b, false)
			write := func(dir, name string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
					b.Fatal(err)
				}
			}
			for i := range files {
				write(root, fmt.Sprintf("file-%04d", i))
			}
			setupGit(b, root, "add", ".")
			setupGit(b, root, "commit", "-qm", "base")
			for i := range 32 {
				name := fmt.Sprintf("worker-%02d", i)
				dir := filepath.Join(filepath.Dir(root), name)
				setupGit(b, root, "worktree", "add", "-qb", name, dir)
				setupGit(b, dir, "commit", "--allow-empty", "-qm", name)
				if i%4 == 0 {
					write(dir, "untracked")
				}
			}
			client, err := newGit()
			if err != nil {
				b.Fatal(err)
			}
			process := client.(gitProcess)
			process.path = path
			process.env = append(process.env, "GIT_CONFIG_NOSYSTEM=1")
			git := &timedGit{gitClient: process, calls: map[string]int{}, spent: map[string]time.Duration{}}
			run := func() ([]byte, time.Duration) {
				start := time.Now()
				report, err := scan(b.Context(), Options{Dir: root}, git, func() time.Time { return time.Time{} })
				elapsed := time.Since(start)
				if err != nil || report.Total != 33 || report.Coverage != "complete" {
					b.Fatalf("incomplete scan after %s: %v %+v", elapsed, err, report)
				}
				raw, err := json.Marshal(report)
				if err != nil {
					b.Fatal(err)
				}
				return raw, elapsed
			}
			want, first := run()
			clear(git.calls)
			clear(git.spent)
			var warm []time.Duration
			for b.Loop() {
				got, elapsed := run()
				if !bytes.Equal(got, want) {
					b.Fatalf("scan report changed:\n%s\n%s", want, got)
				}
				warm = append(warm, elapsed)
			}
			slices.Sort(warm)
			b.ReportMetric(first.Seconds()*1000, "ms/first")
			b.ReportMetric(warm[(len(warm)-1)/2].Seconds()*1000, "ms/p50")
			b.ReportMetric(warm[(len(warm)*95-1)/100].Seconds()*1000, "ms/p95")
			for name, elapsed := range git.spent {
				b.ReportMetric(elapsed.Seconds()*1000/float64(b.N), "ms-"+name+"/op")
				b.ReportMetric(float64(git.calls[name])/float64(b.N), name+"/op")
			}
		})
	}
}
