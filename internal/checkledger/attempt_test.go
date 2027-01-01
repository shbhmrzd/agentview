//go:build darwin || linux

package checkledger

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

const root = "/synthetic/private-project"

var (
	before = "v1:" + strings.Repeat("a", 64)
	after  = "v1:" + strings.Repeat("b", 64)
)

func writer(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func start(t *testing.T, s *Store, checkout, scope string) *Attempt {
	t.Helper()
	a, err := s.Start(t.Context(), checkout, scope, before)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func history(t *testing.T, dir, scope string, limit int) []Entry {
	t.Helper()
	rows, err := History(t.Context(), dir, root, scope, limit)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestAttemptLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "checks ?#%")
	s := writer(t, dir)
	a := start(t, s, root, CI)
	rows := history(t, dir, CI, 1)
	if len(rows) != 1 || rows[0].Result != nil || rows[0].Started.IsZero() ||
		!rows[0].Finished.IsZero() || rows[0].Before != before {
		t.Fatalf("independent reader missed committed start: %+v", rows)
	}
	b := start(t, s, root, Browser)
	zero, nonzero := 0, 7
	ci := Result{After: after, State: "exited", ExitCode: &zero, CICompleted: true}
	browser := Result{After: before, State: "exited", ExitCode: &nonzero, Passed: 12}
	if err := b.Finish(t.Context(), browser); err != nil {
		t.Fatal(err)
	}
	if err := a.Finish(t.Context(), ci); err != nil {
		t.Fatal(err)
	}
	if err := a.Finish(t.Context(), Result{State: "interrupted"}); !errors.Is(err, ErrFinal) {
		t.Fatalf("duplicate finish: %v", err)
	}
	newer := start(t, s, root, CI)
	start(t, s, root+"/other", CI)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rows = history(t, dir, CI, MaxHistory)
	if len(rows) != 2 || rows[0].ID != newer.id || rows[0].Result != nil ||
		rows[1].ID != a.id || rows[1].Finished.IsZero() || !reflect.DeepEqual(rows[1].Result, &ci) {
		t.Fatalf("CI history: %+v", rows)
	}
	rows = history(t, dir, Browser, MaxHistory)
	if len(rows) != 1 || !reflect.DeepEqual(rows[0].Result, &browser) {
		t.Fatalf("browser history: %+v", rows)
	}
	if rows = history(t, dir, CI, 1); len(rows) != 1 || rows[0].ID != newer.id {
		t.Fatal("older completion hid a newer unfinished attempt")
	}
}

func TestConcurrentFinish(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ledger")
	a := start(t, writer(t, dir), root, CI)
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- a.Finish(t.Context(), Result{State: "timed_out"}) }()
	}
	var winners int
	for range cap(errs) {
		switch err := <-errs; err {
		case nil:
			winners++
		case ErrFinal:
		default:
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("%d successful finalizations", winners)
	}
	got := history(t, dir, CI, 1)
	if len(got) != 1 || got[0].Result == nil || *got[0].Result != (Result{State: "timed_out"}) {
		t.Fatalf("timeout must not imply exit zero or matching inputs: %+v", got)
	}
}

func TestRejectInvalidEvidence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ledger")
	s := writer(t, dir)
	ctx := t.Context()
	for _, limit := range []int{-1, 0, MaxHistory + 1} {
		if _, err := History(ctx, dir, root, CI, limit); err != errInvalid {
			t.Fatal("invalid limit accepted")
		}
	}
	for _, args := range [][3]string{
		{"relative", CI, before}, {root, "private-command", before},
		{root, CI, "private-data"}, {root, CI, "v1:" + strings.Repeat("z", 64)},
	} {
		if a, err := s.Start(ctx, args[0], args[1], args[2]); err != errInvalid || a != nil {
			t.Fatal("invalid start accepted")
		}
	}
	a := start(t, s, root, CI)
	zero := 0
	for _, bad := range []Result{
		{State: "private-output"}, {State: "interrupted", After: "private-data"},
		{State: "exited"}, {State: "exited", ExitCode: &zero, Passed: 8},
		{State: "timed_out", ExitCode: &zero}, {State: "incomplete", CICompleted: true},
	} {
		if err := a.Finish(ctx, bad); err != errInvalid {
			t.Fatalf("invalid result accepted: %v", err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := a.Finish(canceled, Result{State: "not_started"}); err == nil {
		t.Fatal("canceled write reported success")
	}
	if rows := history(t, dir, CI, MaxHistory); len(rows) != 1 || rows[0].Result != nil {
		t.Fatalf("invalid or canceled write changed history: %+v", rows)
	}
	data, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil || bytes.Contains(data, []byte("private-")) {
		t.Fatal("raw root, command or output persisted")
	}
}

func TestProcessExit(t *testing.T) {
	const crash = 71
	if dir := os.Getenv("AGENTVIEW_TEST_LEDGER_DIR"); dir != "" {
		phase := os.Getenv("AGENTVIEW_TEST_FINISH")
		if phase == "during" {
			err := sqlite.RegisterScalarFunction("crash_during_finish", 0,
				func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
					os.Exit(crash)
					return nil, nil
				})
			if err != nil {
				t.Fatal(err)
			}
		}
		s := writer(t, dir)
		a := start(t, s, root, Browser)
		switch phase {
		case "during":
			_, err := s.db.Exec(`CREATE TEMP TRIGGER crash AFTER UPDATE ON attempts
				BEGIN SELECT crash_during_finish(); END`)
			if err != nil {
				t.Fatal(err)
			}
			code := 0
			err = a.Finish(t.Context(), Result{State: "exited", ExitCode: &code, Passed: 42, After: before})
			t.Fatalf("expected exit inside the final write, got %v", err)
		case "after":
			if err := a.Finish(t.Context(), Result{State: "interrupted"}); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(crash) // Do not run any cleanup, including closing the database.
	}
	dir := filepath.Join(t.TempDir(), "ledger")
	for _, finish := range []string{"before", "during", "after"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessExit$")
		cmd.Env = append(os.Environ(), "AGENTVIEW_TEST_LEDGER_DIR="+dir, "AGENTVIEW_TEST_FINISH="+finish)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != crash {
			t.Fatalf("child did not reach requested exit point: %v %s", err, out)
		}
	}
	rows := history(t, dir, Browser, 3)
	if len(rows) != 3 || rows[2].Result != nil || rows[1].Result != nil ||
		rows[0].Result == nil || rows[0].Result.State != "interrupted" {
		t.Fatalf("lost or incorrectly finalized attempt: %+v", rows)
	}
}
