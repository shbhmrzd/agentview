package index

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Report counts newly committed blocks. Pending marks an unterminated tail,
// including a line that exceeded the record limit before its newline.
type Report struct {
	Checkpoint Checkpoint `json:"checkpoint"`
	Reset      string     `json:"reset,omitempty"`
	Pending    bool       `json:"pending"`
	Indexed    int        `json:"indexed"`
}

// SupportsProvider keeps new JSONL readers out of the durable index until
// their replay and event semantics have been reviewed for persistence.
func SupportsProvider(name string) bool {
	return name == "claude" || name == "codex" || name == "copilot"
}

// resume verifies the committed bytes while rebuilding the decoder and call
// tracker. Freeze bounds this pass even if the agent keeps appending records.
func resume(ctx context.Context, src Source, cp Checkpoint) (*observe.Reader, *observe.Normalizer, error) {
	return replay(ctx, src, cp, nil)
}

func replay(ctx context.Context, src Source, cp Checkpoint, visitContent func(observe.Event)) (*observe.Reader, *observe.Normalizer, error) {
	if !SupportsProvider(src.Provider) {
		return nil, nil, fmt.Errorf("indexing requires a JSONL provider")
	}
	if src.Scope == "" || !filepath.IsAbs(src.Path) || filepath.Clean(src.Path) != src.Path {
		return nil, nil, fmt.Errorf("expected scope and absolute clean source path")
	}
	r, err := observe.NewCheckpointReader(src.Path, observe.DefaultMaxRecordBytes, observe.DefaultBatchBytes)
	if err != nil {
		return nil, nil, err
	}
	r.Freeze()
	n, err := observe.NewNormalizerWithOptions(src.Provider, observe.NormalizerOptions{
		Scope: src.Scope, IncludeContent: visitContent != nil,
	})
	if err != nil {
		return nil, nil, err
	}
	if cp.Generation != 0 {
		if err := r.VisitPrefix(ctx, cp.Through, cp.Digest, n, visitContent); err != nil {
			n.Close()
			return nil, nil, err
		}
	}
	return r, n, nil
}

// Verify checks that a search result's generation is still current and its
// committed prefix remains available. Appends beyond the prefix are allowed.
func (s *Store) Verify(ctx context.Context, src Source, cp Checkpoint) error {
	if cp.Generation == 0 {
		return fmt.Errorf("source has no checkpoint")
	}
	r, n, err := resume(ctx, src, cp)
	if err != nil {
		return err
	}
	defer n.Close()
	if cp.Through == 0 {
		// Empty prefix replay has not opened the source.
		if _, err := r.ReadBatch(); err != nil {
			return err
		}
	}
	current, err := s.Progress(ctx, src)
	if err != nil {
		return err
	}
	if current != cp {
		return ErrConflict
	}
	return nil
}

// IndexFile reads a bounded batch at a time. An error discards all speculative
// state. A retry starts from the store, including any earlier committed batches.
func (s *Store) IndexFile(ctx context.Context, src Source) (Report, error) {
	cp, err := s.Progress(ctx, src)
	if err != nil {
		return Report{}, err
	}
	report := Report{Checkpoint: cp}
	var reset string
	r, n, err := resume(ctx, src, cp)
	if errors.Is(err, observe.ErrPrefixChanged) {
		info, statErr := os.Lstat(src.Path)
		if statErr != nil {
			return report, statErr
		}
		reset = "source.rewritten"
		if info.Size() < cp.Through {
			reset = "source.truncated"
		}
		r, n, err = resume(ctx, src, Checkpoint{})
	}
	if err != nil {
		return report, err
	}
	defer n.Close()

	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		read, err := r.ReadBatch()
		if err != nil {
			return report, err
		}
		b := Batch{Through: read.CompleteThrough, Digest: read.PrefixDigest, Reset: reset}
		for _, record := range read.Records {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			for _, e := range n.Normalize(record, time.Now()) {
				b.Events = append(b.Events, metadata(e))
			}
		}
		// A truncation can leave only an empty file or a partial line.
		// Switch generations even when there are no new blocks to write.
		if reset != "" || b.Through > report.Checkpoint.Through {
			next, err := s.Apply(ctx, src, report.Checkpoint, b)
			if err != nil {
				return report, err
			}
			report.Checkpoint = next
			report.Indexed += len(b.Events)
			if reset != "" {
				report.Reset, reset = reset, ""
			}
		}
		if !read.HasMore {
			report.Pending = read.PendingBytes > 0 || read.Discarding
			return report, nil
		}
	}
}

func metadata(e observe.Event) Event {
	out := Event{
		Position: Position{Offset: e.Source.Offset, Block: e.Source.BlockIndex},
		End:      e.Source.EndOffset, Kind: e.Kind, SessionKey: e.SessionKey,
		Tool: safeTool(e.ToolName), ProjectKey: ProjectKey(e.WorkingDirectory),
		Failed: e.Failed(), Inherited: e.Inherited,
	}
	if e.TimeStatus == "source" {
		out.OccurredAt, _ = time.Parse(time.RFC3339Nano, e.OccurredAt)
	}
	if e.Call != nil && e.Call.Status == "paired" && e.Call.Request != nil {
		req := e.Call.Request.Source
		out.Request = &Position{Offset: req.Offset, Block: req.BlockIndex}
	}
	return out
}
