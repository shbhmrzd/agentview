package verify

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

type afterBatch struct {
	observe.SourceReader
	once func()
}

func (r *afterBatch) ReadBatch() (observe.Batch, error) {
	b, err := r.SourceReader.ReadBatch()
	if r.once != nil && b.HasMore {
		r.once()
		r.once = nil
	}
	return b, err
}

func TestLargeSummaryNoPrefixOnInterruption(t *testing.T) {
	data, err := os.ReadFile("../../tests/browser/fixtures/timeline/rollout-cart.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"cancel", "rotate", "truncate", "retention"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "source.jsonl")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			// The first batch already contains a paired check.
			r, err := observe.NewReader(path, 4096, 1024)
			if err != nil {
				t.Fatal(err)
			}
			r.Freeze()
			n, err := observe.NewNormalizer("codex", true)
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader := &afterBatch{SourceReader: r, once: func() {
				switch kind {
				case "cancel":
					cancel()
				case "rotate":
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, data, 0600); err != nil {
						t.Fatal(err)
					}
				case "truncate":
					if err := os.Truncate(path, 0); err != nil {
						t.Fatal(err)
					}
				}
			}}
			limit := MaxSourceBytes
			if kind == "retention" {
				limit = 1
			}
			events, retained, err := readLarge(ctx, reader, n, true, int64(len(data)), limit)
			if reader.once != nil || err == nil || events != nil || retained != 0 ||
				(kind == "cancel" && !errors.Is(err, context.Canceled)) ||
				(kind == "retention" && !errors.Is(err, ErrSummaryContent)) {
				t.Fatalf("returned %d events, %d retained bytes, %v", len(events), retained, err)
			}
		})
	}
}

func TestLargeSummaryKeepsEarlyFailureAndLongCheckOutput(t *testing.T) {
	raw, err := os.ReadFile("../../tests/browser/fixtures/timeline/rollout-cart.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	// A contradiction after 64 KiB cannot be dropped as bulky log text.
	long := strings.Repeat("x", maxRevisionOutput+1) + `\\nFAIL  demo/cart  0.05s`
	raw = bytes.Replace(raw, []byte("ok  demo/cart  0.03s"), []byte(`ok  demo/cart  0.03s\\n`+long), 1)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	events, retained, err := ReadLargeSummary(t.Context(), "codex", path, observe.DefaultMaxRecordBytes, "local", true, int64(len(raw)))
	if err != nil || retained <= maxRevisionOutput {
		t.Fatalf("retained=%d, err=%v", retained, err)
	}
	report := Analyze(events)
	if len(report.Scopes) != 1 || len(report.Scopes[0].Checks) != 2 || report.Scopes[0].Checks[0].Outcome != OutcomeFail ||
		report.Scopes[0].Checks[1].Outcome != OutcomeAmbiguous {
		t.Fatalf("lost early failure or contradictory output: %+v", report.Scopes)
	}
}
