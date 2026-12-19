package index

import (
	"crypto/sha256"
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"modernc.org/sqlite"
)

// Exit the writer process inside Apply or just after commit, bypassing all
// defers. The SQL function and trigger exist only in the child test process.
func TestProcessExitDuringWrite(t *testing.T) {
	const interrupted = 81
	const committed = 82
	src := Source{Provider: "claude", Scope: "local", Path: "/synthetic/session.jsonl"}
	batch := Batch{Through: 4, Digest: sha256.Sum256([]byte("abc\n")), Events: []Event{
		{End: 4, Kind: "message.assistant"},
		{End: 4, Position: Position{Block: 1}, Kind: "tool.requested"},
	}}
	if dir := os.Getenv("AGENTVIEW_TEST_WRITER_DIR"); dir != "" {
		err := sqlite.RegisterScalarFunction("stop_writer", 0,
			func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
				os.Exit(interrupted)
				return nil, nil
			})
		if err != nil {
			t.Fatal(err)
		}
		s := openTestStore(t, dir)
		if os.Getenv("AGENTVIEW_TEST_WRITER_PHASE") == "during" {
			_, err := s.db.Exec(`CREATE TEMP TRIGGER stop_before_second BEFORE INSERT ON events
				WHEN NEW.block = 1 BEGIN SELECT stop_writer(); END`)
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Apply(t.Context(), src, Checkpoint{}, batch); err != nil {
			t.Fatal(err)
		}
		os.Exit(committed)
	}

	for _, phase := range []string{"during", "after"} {
		t.Run(phase, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "private")
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessExitDuringWrite$")
			cmd.Env = append(os.Environ(), "AGENTVIEW_TEST_WRITER_DIR="+dir, "AGENTVIEW_TEST_WRITER_PHASE="+phase)
			out, err := cmd.CombinedOutput()
			want := committed
			if phase == "during" {
				want = interrupted
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != want {
				t.Fatalf("unexpected child exit %v, wanted %d: %s", err, want, out)
			}
			s := openTestStore(t, dir)
			if phase == "during" {
				assertStored(t, s, src, Checkpoint{}, 0)
				if _, err := s.Apply(t.Context(), src, Checkpoint{}, batch); err != nil {
					t.Fatal(err)
				}
			}
			assertStored(t, s, src, Checkpoint{Generation: 1, Through: 4, Digest: batch.Digest}, 2)
		})
	}
}
