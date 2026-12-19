//go:build integration && (darwin || linux)

package integration_test

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/index"
	"modernc.org/sqlite"
)

// Facts use physical locations or fixture roles, never tool arguments. An
// empty request forbids a link. Empty outcome means the view does not report
// one, which differs from a provider's explicit "unknown".
type fact struct {
	at, kind, request, outcome string
}

func checkFacts(t *testing.T, stage string, want, got []fact) {
	t.Helper()
	expected := make(map[string]fact)
	seen := make(map[string]bool)
	var lost, duplicate, unexpected, wrong, linked, missed, required, unknown, observed, changed int
	for _, w := range want {
		if _, ok := expected[w.at]; ok {
			t.Fatalf("duplicate expected position %s", w.at)
		}
		expected[w.at] = w
		if w.request != "" {
			required++
		}
		if w.outcome == "unknown" {
			unknown++
		}
	}
	for _, g := range got {
		if g.request != "" {
			linked++
			if seen[g.at] || g.request != expected[g.at].request {
				wrong++
			}
		}
		if seen[g.at] {
			duplicate++
			continue
		}
		seen[g.at] = true
		w, ok := expected[g.at]
		if !ok {
			unexpected++
			continue
		}
		if w.kind != g.kind || w.outcome != g.outcome {
			changed++
		}
		if g.outcome == "unknown" && w.outcome == "unknown" {
			observed++
		}
		if w.request != "" && g.request != w.request {
			missed++
		}
	}
	for at, w := range expected {
		if !seen[at] {
			lost++
			if w.request != "" {
				missed++
			}
		}
	}
	t.Logf("%s lost=%d/%d duplicated=%d/%d unexpected=%d/%d mismatched=%d/%d incorrect_links=%d/%d missed_links=%d/%d explicit_unknowns=%d/%d",
		stage, lost, len(want), duplicate, len(got), unexpected, len(got), changed, len(want), wrong, linked, missed, required, observed, unknown)
	if lost+duplicate+unexpected+changed+wrong+missed != 0 {
		t.Fatalf("%s expected %v, got %v", stage, want, got)
	}
}

func TestFaultScenarios(t *testing.T) {
	// Skip the race runtime's one-second exit delay in short-lived child
	// processes. All producer and viewer handshakes are explicitly awaited.
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	count := 1
	if raw := os.Getenv("AGENTVIEW_FAULT_SEEDS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 20 {
			t.Fatal("AGENTVIEW_FAULT_SEEDS must be 1–20")
		}
		count = n
	}
	for i := range count {
		seed := int64(41 + i)
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			t.Run("index", func(t *testing.T) { testIndexRecovery(t, seed) })
			t.Run("parent_first", func(t *testing.T) { testHandoff(t, seed, []string{"parent", "child"}) })
			t.Run("child_first", func(t *testing.T) { testHandoff(t, seed, []string{"child", "parent"}) })
			t.Run("pruned_snapshot", func(t *testing.T) { testPrunedSnapshot(t, seed) })
		})
	}
}

type crashPoint struct {
	name, trigger string
	exit          int
}

var crashPoints = []crashPoint{
	{"before_write", "BEFORE UPDATE ON checkpoints", 71},
	{"mid_batch", "AFTER INSERT ON events WHEN NEW.block=0", 72},
	{"before_commit", "AFTER INSERT ON events WHEN NEW.block=1", 73},
	{"before_ack", "", 74},
}

// Only the test subprocess installs these TEMP triggers. The parent observes
// the phase-specific process exit, not a timer or a product-side fault flag.
func runFaultWriter(phase string) error {
	for _, point := range crashPoints {
		if point.name != phase {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), operationDeadline)
		defer cancel()
		root, err := os.Getwd()
		if err != nil {
			return err
		}
		if point.trigger != "" {
			err = sqlite.RegisterScalarFunction("stop_at_barrier", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
				os.Exit(point.exit)
				return nil, nil
			})
			if err != nil {
				return err
			}
			sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
				_, err := conn.ExecContext(ctx, "CREATE TEMP TRIGGER halt "+point.trigger+" BEGIN SELECT stop_at_barrier(); END", nil)
				return err
			})
		}
		s, err := index.Open(ctx, filepath.Join(root, "state"))
		if err != nil {
			return err
		}
		report, err := s.IndexFile(ctx, index.Source{Provider: "claude", Scope: "local", Path: filepath.Join(root, "source.jsonl")})
		if err != nil {
			return err
		}
		if point.name == "before_ack" && report.Indexed == 2 {
			os.Exit(point.exit)
		}
		return fmt.Errorf("writer missed %s", phase)
	}
	return fmt.Errorf("unknown fault phase")
}

func runFaultCLI(t *testing.T, root string, dst any, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*operationDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, agentviewBinary, append(args, "--store", filepath.Join(root, "state"))...)
	cmd.Dir = root
	data, err := cmd.CombinedOutput()
	if err != nil || json.Unmarshal(data, dst) != nil || bytes.Contains(data, []byte(payloadCanary)) {
		t.Fatalf("fault CLI %s failed, invalid report or payload leak: %v", args[0], err)
	}
}

func faultIndex(t *testing.T, root string, through, indexed int, pending bool) {
	t.Helper()
	var report index.Report
	runFaultCLI(t, root, &report, "index", "--agent", "claude", "--file", "source.jsonl")
	if report.Checkpoint.Generation != 1 || report.Checkpoint.Through != int64(through) || report.Indexed != indexed || report.Pending != pending {
		t.Fatalf("checkpoint %+v, want through=%d indexed=%d pending=%t", report, through, indexed, pending)
	}
}

func faultSearch(t *testing.T, root, verification string, through int) []fact {
	t.Helper()
	var page struct {
		Matches []struct {
			index.Hit
			Verification string
		}
	}
	runFaultCLI(t, root, &page, "search", "--verify", "--archived")
	var found []fact
	for _, h := range page.Matches {
		if h.Verification != verification || h.Generation != 1 || h.Through != int64(through) || h.Archived || h.Path != filepath.Join(root, "source.jsonl") {
			t.Fatalf("verification=%s generation=%d through=%d archived=%t", h.Verification, h.Generation, h.Through, h.Archived)
		}
		f := fact{at: fmt.Sprintf("%d.%d", h.Position.Offset, h.Position.Block), kind: h.Kind}
		if h.Request != nil {
			f.request = fmt.Sprintf("%d.%d", h.Request.Offset, h.Request.Block)
		}
		if h.Failed {
			f.outcome = "failure"
		}
		found = append(found, f)
	}
	return found
}

func testIndexRecovery(t *testing.T, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	// A and B start in distinct blocks of a single request. B is reused
	// before either returns. Only the first return of A may link.
	row := func(role, blocks string) []byte {
		return []byte(fmt.Sprintf(`{"type":"%s","sessionId":"run-%d","message":{"content":[%s]}}`+"\n", role, seed, blocks))
	}
	start := row("assistant", `{"type":"text","text":"checking"},{"type":"tool_use","id":"A","name":"Bash","input":{}},{"type":"tool_use","id":"B","name":"Read","input":{}}`)
	next := row("assistant", `{"type":"text","text":"`+payloadCanary+`"},{"type":"tool_use","id":"B","name":"Read","input":{}}`)
	returns := row("user", `{"type":"tool_result","tool_use_id":"A","is_error":true},{"type":"tool_result","tool_use_id":"B"},{"type":"tool_result","tool_use_id":"absent"},{"type":"tool_result","tool_use_id":"A","is_error":true}`)
	cut := 1 + rng.Intn(len(next)-1)
	mid, end := len(start)+len(next), len(start)+len(next)+len(returns)
	b, c := strconv.Itoa(len(start)), strconv.Itoa(mid)
	want := []fact{
		{"0.0", "message.assistant", "", ""}, {"0.1", "tool.requested", "", ""}, {"0.2", "tool.requested", "", ""},
		{b + ".0", "message.assistant", "", ""}, {b + ".1", "tool.requested", "", ""},
		{c + ".0", "tool.result", "0.1", "failure"}, {c + ".1", "tool.result", "", ""}, {c + ".2", "tool.result", "", ""}, {c + ".3", "tool.result", "", "failure"},
	}
	base := directoryRoot(t)
	if err := os.WriteFile(filepath.Join(base, "source.jsonl"), bytes.Join([][]byte{start, next, returns}, nil), 0600); err != nil {
		t.Fatal(err)
	}
	faultIndex(t, base, end, len(want), false)
	reference := faultSearch(t, base, "prefix_matches", end)
	checkFacts(t, "uninterrupted", want, reference)
	for _, point := range crashPoints {
		t.Run(point.name, func(t *testing.T) {
			root := directoryRoot(t)
			w := startFixtureWriter(t, filepath.Join(root, "source.jsonl"))
			w.send(t, "append", append(bytes.Clone(start), next[:cut]...))
			faultIndex(t, root, len(start), 3, true)
			w.send(t, "append", next[cut:])
			child, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*operationDeadline)
			defer cancel()
			cmd := exec.CommandContext(ctx, child, "fault-index-child", point.name)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != point.exit || len(out) != 0 {
				t.Fatalf("seed=%d cut=%d expected phase exit %d, got %v %q", seed, cut, point.exit, err, out)
			}
			committed, through := 3, len(start)
			if point.name == "before_ack" {
				committed, through = 5, mid
			}
			w.send(t, "hide", nil)
			checkFacts(t, "missing source", want[:committed], faultSearch(t, root, "unavailable", through))
			w.send(t, "show", nil)
			w.send(t, "append", returns)
			begin := time.Now()
			faultIndex(t, root, end, len(want)-committed, false)
			t.Logf("seed=%d cut=%d recovery=%s n=1", seed, cut, time.Since(begin))
			faultIndex(t, root, end, 0, false)
			recovered := faultSearch(t, root, "prefix_matches", end)
			checkFacts(t, "recovered", want, recovered)
			if !slices.Equal(reference, recovered) {
				t.Fatal("uninterrupted and recovered search order differs")
			}
			w.assertUnchanged(t)
		})
	}
}
