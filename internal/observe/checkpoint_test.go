package observe_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func checkpointReader(t *testing.T, path string, maxRecord, batchBytes int) *observe.Reader {
	t.Helper()
	r, err := observe.NewCheckpointReader(path, maxRecord, batchBytes)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func readCheckpoint(t *testing.T, r *observe.Reader, prefix []byte) observe.Batch {
	t.Helper()
	b, err := r.ReadBatch()
	if err != nil {
		t.Fatal(err)
	}
	if b.CompleteThrough != int64(len(prefix)) || b.PrefixDigest != sha256.Sum256(prefix) {
		t.Fatalf("read through %d, checkpoint (%d, %x), want (%d, %x)", b.ReadThrough, b.CompleteThrough, b.PrefixDigest, len(prefix), sha256.Sum256(prefix))
	}
	return b
}

func TestCheckpointRawBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.jsonl")
	data := []byte("abc\r\n\nxy\np")
	writeSource(t, path, data)
	r := checkpointReader(t, path, 64, 2)
	for _, end := range []int{0, 0, 6, 6, 9, 9} {
		b := readCheckpoint(t, r, data[:end])
		if end == 6 && b.ReadThrough == 6 && (len(b.Records) != 1 || string(b.Records[0].Data) != "abc") {
			t.Fatalf("CRLF or blank line handling changed: %+v", b)
		}
	}
}

func TestCheckpointOversizedAcrossBatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	const limit = 64
	line := append([]byte("{\"type\":\"compacted\",\"payload\":\""), bytes.Repeat([]byte("x"), 40000)...)
	line = append(line, '"', '}')
	writeSource(t, path, line)
	legacy, err := observe.NewReader(path, limit, 1024)
	if err != nil {
		t.Fatal(err)
	}
	first, err := legacy.ReadBatch()
	if err != nil || len(first.Records) != 1 || first.Records[0].Diagnostic != "record.oversized" {
		t.Fatalf("legacy reader should warn immediately: %+v, %v", first, err)
	}
	r := checkpointReader(t, path, limit, 10000)
	for i := 0; i < 5; i++ {
		if b := readCheckpoint(t, r, nil); len(b.Records) != 0 || !b.Discarding {
			t.Fatalf("premature oversized record: %+v", b)
		}
	}
	line = append(line, '\n')
	writeSource(t, path, line)
	b := readCheckpoint(t, r, line)
	if len(b.Records) != 1 || b.Discarding {
		t.Fatalf("expected one completed oversized record: %+v", b)
	}
	rec := b.Records[0]
	if rec.Diagnostic != "record.oversized" || rec.Header == nil || rec.Source.Offset != 0 || rec.Source.EndOffset != limit+1 {
		t.Fatalf("lost the oversized prefix or overstated its range: %+v", rec)
	}
	if b := readCheckpoint(t, r, line); len(b.Records) != 0 {
		t.Fatal("oversized marker repeated on idle poll")
	}
}

func TestCheckpointReplacementClearsPendingOversize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.jsonl")
	writeSource(t, path, []byte("old\noversized"))
	r := checkpointReader(t, path, 4, 128)
	if b := readCheckpoint(t, r, []byte("old\n")); !b.Discarding {
		t.Fatal("expected a pending oversized line")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeSource(t, path, []byte("new\n"))
	b := readCheckpoint(t, r, []byte("new\n"))
	if b.Generation != 2 || len(b.Records) != 2 || b.Records[0].Diagnostic != "source.replaced" || string(b.Records[1].Data) != "new" {
		t.Fatalf("replacement inherited state: %+v", b)
	}
}

func TestCheckpointReplayRestoresMultiBlockRequest(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "claude.synthetic.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfterN(data, []byte("\n"), 4)
	end := len(lines[0]) + len(lines[1])
	path := filepath.Join(t.TempDir(), "source.jsonl")
	writeSource(t, path, data[:end+10]) // Result is incomplete at shutdown.
	first := readCheckpoint(t, checkpointReader(t, path, 4096, 4096), data[:end])
	if len(first.Records) != 2 {
		t.Fatalf("unexpected initial records: %d", len(first.Records))
	}
	writeSource(t, path, data[:end+len(lines[2])])
	r := checkpointReader(t, path, 4096, 4096)
	n, err := observe.NewNormalizer("claude", false)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := r.ReplayPrefix(t.Context(), first.CompleteThrough, first.PrefixDigest, n); err != nil {
		t.Fatal(err)
	}
	next := readCheckpoint(t, r, data[:end+len(lines[2])])
	if len(next.Records) != 1 || next.Records[0].Source.Offset != int64(end) {
		t.Fatalf("replayed history or skipped result: %+v", next)
	}
	events := n.Normalize(next.Records[0], time.Time{})
	if len(events) != 1 || events[0].Call == nil || events[0].Call.Status != "paired" || events[0].Call.Request == nil {
		t.Fatalf("expected a paired result after restart: %+v", events)
	}
	req := events[0].Call.Request.Source
	if req.Offset != int64(len(lines[0])) || req.BlockIndex != 1 || events[0].Source.BlockIndex != 0 {
		t.Fatalf("incorrect request or result position: %+v, %+v", req, events[0].Source)
	}
	raw, err := json.Marshal(req)
	if err != nil || bytes.Contains(raw, []byte(`"BlockIndex":`)) || bytes.Contains(raw, []byte(`"block_index":`)) {
		t.Fatalf("internal block index exposed: %s, %v", raw, err)
	}
}

func TestCheckpointReplayRejectsInvalidPrefix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.jsonl")
	writeSource(t, path, []byte("one\ntwo\n"))
	for _, tc := range []struct {
		name, prefix string
		want         error
	}{
		{"same size rewrite", "ONE\ntwo\n", observe.ErrPrefixChanged},
		{"inside line", "one\ntw", observe.ErrPrefixChanged},
		{"shortened", "one\ntwo\nthree\n", observe.ErrPrefixChanged},
		{"canceled", "one\n", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkpointReader(t, path, 64, 3)
			n, err := observe.NewNormalizer("claude", false)
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.want == context.Canceled {
				cancel()
			}
			err = r.ReplayPrefix(ctx, int64(len(tc.prefix)), sha256.Sum256([]byte(tc.prefix)), n)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
