//go:build darwin || linux

package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Vary completion order without using the wall clock to decide report order.
func TestWorkerLimitAndOrdering(t *testing.T) {
	common := t.TempDir()
	oid := strings.Repeat("b", 40)
	root := func(i int) string { return filepath.Join(common, fmt.Sprintf("checkout-%02d", i)) }
	var registry strings.Builder
	for i := range 10 {
		if err := os.Mkdir(root(i), 0700); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&registry, "worktree %s\x00HEAD %s\x00branch refs/heads/main\x00\x00", root(i), oid)
	}
	var active, comparisons atomic.Int32
	var first string
	for pass := range 2 {
		client := instrumented(func(ctx context.Context, dir string, a ...string) ([]byte, error) {
			if active.Add(1) > 4 {
				t.Error("too many concurrent requests")
			}
			defer active.Add(-1)
			var value string
			switch a[0] {
			case "rev-parse":
				switch a[1] {
				case "--show-toplevel":
					value = dir
				case "--absolute-git-dir", "--path-format=absolute":
					value = common
				case "--is-inside-work-tree":
					value = "true\n\n" + common
					if a[len(a)-1] == "--" {
						value += "\n" + oid + "\nrefs/heads/main\n--"
					}
				case "--verify":
					value = oid
				case "--is-shallow-repository":
					value = "false"
				default:
					t.Errorf("unexpected args %q", a)
				}
			case "worktree":
				return []byte(registry.String()), nil
			case "config":
				return nil, errGitMiss
			case "check-ref-format":
				return nil, nil
			case "show-ref":
				value = strings.Repeat("f", 40)
			case "merge-base":
				value = oid
			case "rev-list":
				comparisons.Add(1)
				value = "1\t0"
			case "cat-file":
				value = "commit"
			case "symbolic-ref":
				value = "refs/heads/main"
			case "status":
				if dir == root(pass) {
					time.Sleep(10 * time.Millisecond)
				}
				if dir == root(9) {
					return nil, context.DeadlineExceeded
				}
				if dir == root(8) {
					return []byte("# branch.oid " + oid + "\x00# branch.head other\x00"), nil
				}
				return []byte("# branch.oid " + oid + "\x00# branch.head main\x00"), nil
			default:
				t.Errorf("unexpected args %q", a)
			}
			return []byte(value + "\n"), nil
		})
		report, err := scan(t.Context(), Options{Dir: root(5), Base: "refs/heads/main", IncludePaths: true}, client, func() time.Time { return time.Unix(1, 0) })
		if err != nil || report.Total != 10 || report.Coverage != "partial" || *report.Worktrees[0].Path != root(5) || report.Worktrees[1].Gaps[0] != "identity_changed" || report.Worktrees[2].Gaps[0] != "timeout" {
			t.Fatal(report, err)
		}
		b, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if pass == 1 && first != string(b) {
			t.Fatal("completion order changed the JSON")
		}
		first = string(b)
		if comparisons.Load() != int32(pass+1) {
			t.Error("comparison cache must be scoped to one scan")
		}
	}
}

func TestPinnedComparison(t *testing.T) {
	base, oid := strings.Repeat("a", 40), strings.Repeat("c", 40)
	c := comparison{base: Base{OID: &base}}
	for _, counts := range []string{"2\t5\n", "-1\t5\n", "1\t9x\n", "1\t9223372036854775808\n"} {
		client := instrumented(func(ctx context.Context, dir string, a ...string) ([]byte, error) {
			if a[0] == "merge-base" && a[1] == base && a[2] == oid {
				return []byte("ancestor\n"), nil
			}
			if a[0] != "rev-list" || a[3] != base+"..."+oid {
				t.Fatalf("unexpected range %q", a)
			}
			return []byte(counts), nil
		})
		w := Worktree{OID: &oid}
		c.measure(t.Context(), client, ".", &w)
		if counts == "2\t5\n" {
			if *w.Ahead != 5 || *w.Behind != 2 {
				t.Fatal(w)
			}
		} else if w.Ahead != nil || w.Behind != nil || len(w.Gaps) != 1 {
			t.Fatal(w)
		}
	}
}

func TestComparisonOnlyProbesAncestryForTwoSidedCounts(t *testing.T) {
	base, oid := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name, counts string
		mergeErr     error
		want         distance
		probe        bool
	}{
		{"ahead", "0\t4\n", nil, distance{ahead: 4}, false},
		{"behind", "3\t0\n", nil, distance{behind: 3}, false},
		{"inconsistent", "0\t0\n", nil, distance{gap: "comparison_failed"}, false},
		{"diverged", "3\t4\n", nil, distance{ahead: 4, behind: 3}, true},
		{"unrelated", "3\t4\n", errGitMiss, distance{gap: "unrelated"}, true},
		{"timeout", "3\t4\n", context.DeadlineExceeded, distance{gap: "timeout"}, true},
		{"failed", "3\t4\n", errGitFailed, distance{gap: "comparison_failed"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := instrumented(func(_ context.Context, _ string, args ...string) ([]byte, error) {
				calls++
				if calls == 1 && args[0] == "rev-list" {
					return []byte(tc.counts), nil
				}
				if calls != 2 || !tc.probe || args[0] != "merge-base" || args[1] != base || args[2] != oid {
					t.Fatalf("unexpected call %v", args)
				}
				return nil, tc.mergeErr
			})
			got := compareCommits(t.Context(), client, ".", base, oid)
			if got != tc.want || calls == 0 || (calls == 2) != tc.probe {
				t.Fatalf("got %+v in %d calls", got, calls)
			}
		})
	}
}
