package observe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"time"
)

// ErrPrefixChanged means the saved position is no longer a complete,
// matching prefix of the source. A caller must not reuse its generation.
var ErrPrefixChanged = errors.New("source does not match the saved prefix")

// NewCheckpointReader is the JSONL reader for durable observers. Each successful
// batch covers whole lines up to CompleteThrough, including blank lines. Commit
// every normalized block and the checkpoint together. A generation change starts
// a new prefix. The source notice at the start of that batch is not a line.
// On any read or commit error discard this reader and its normalizer.
func NewCheckpointReader(path string, maxRecord, batchBytes int) (*Reader, error) {
	r, err := NewReader(path, maxRecord, batchBytes)
	if err != nil {
		return nil, err
	}
	r.progress = newLineProgress()
	return r, nil
}

type lineProgress struct {
	stream    hash.Hash
	digest    [sha256.Size]byte
	oversized *Record
}

func newLineProgress() *lineProgress {
	return &lineProgress{stream: sha256.New(), digest: sha256.Sum256(nil)}
}

// Hash all bytes once, including CRLF and discarded payloads. Snapshot the
// digest at the last newline in this chunk before hashing any partial tail.
func (p *lineProgress) consume(data []byte) {
	if end := bytes.LastIndexByte(data, '\n') + 1; end > 0 {
		p.stream.Write(data[:end])
		p.stream.Sum(p.digest[:0])
		data = data[end:]
	}
	p.stream.Write(data)
}

// ReplayPrefix restores decoder and pending-call state without emitting history.
// Use a fresh checkpoint reader and normalizer with the same projection settings.
// The next ReadBatch starts at through. Discard both objects on failure.
func (r *Reader) ReplayPrefix(ctx context.Context, through int64, digest [sha256.Size]byte, n *Normalizer) error {
	return r.VisitPrefix(ctx, through, digest, n, nil)
}

// VisitPrefix replays a checkpoint with an optional in-memory projection.
// Events are provisional: discard all projected results unless it returns nil.
func (r *Reader) VisitPrefix(ctx context.Context, through int64, digest [sha256.Size]byte, n *Normalizer, visit func(Event)) error {
	if r.progress == nil || r.identity != nil || n == nil || n.generation != 0 || through < 0 {
		return fmt.Errorf("prefix replay requires a new checkpoint reader, a fresh normalizer and a nonnegative offset")
	}
	size := r.batchBytes
	defer func() { r.batchBytes = size }()
	for r.offset < through {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := r.offset
		r.batchBytes = int(min(int64(size), through-start))
		b, err := r.ReadBatch()
		if err != nil {
			return err
		}
		if b.Generation != 1 || r.offset == start {
			return ErrPrefixChanged
		}
		for _, record := range b.Records {
			if err := ctx.Err(); err != nil {
				return err
			}
			events := n.Normalize(record, time.Time{})
			if visit != nil {
				for _, e := range events {
					visit(e)
				}
			}
		}
	}
	if r.lineStart != through || r.progress.digest != digest {
		return ErrPrefixChanged
	}
	return ctx.Err()
}
