package index

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// Source identifies a local file. Generations separate successive histories
// at the same path even when their byte ranges overlap.
type Source struct {
	Provider, Scope, Path string
}

type Checkpoint struct {
	Generation, Through int64
	Digest              [32]byte
}

type Position struct {
	Offset int64
	Block  int
}

// Event deliberately has no free-form content, titles, native arguments or
// nested events. SessionKey is the observer's SHA-256 hex key, if known.
// Failed records positive evidence of failure only.
type Event struct {
	Position   Position
	End        int64
	Kind       string
	SessionKey string
	OccurredAt time.Time
	Failed     bool
	Inherited  bool
	Request    *Position
}

// Batch contains all projected blocks in an ordered set of complete lines.
// Blank lines can advance Through without producing any events.
type Batch struct {
	Through int64
	Digest  [32]byte
	Reset   string
	Events  []Event
}

var ErrConflict = errors.New("checkpoint changed, reload before continuing")

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func progress(ctx context.Context, q rowReader, src Source) (int64, Checkpoint, error) {
	var id int64
	var cp Checkpoint
	var digest []byte
	err := q.QueryRowContext(ctx, `SELECT s.id, c.generation, c.through, c.digest
		FROM sources s JOIN checkpoints c ON c.source_id = s.id
		WHERE s.provider=? AND s.scope=? AND s.path=?
		ORDER BY c.generation DESC LIMIT 1`, src.Provider, src.Scope, src.Path).
		Scan(&id, &cp.Generation, &cp.Through, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, Checkpoint{}, nil
	}
	if err != nil {
		return 0, Checkpoint{}, err
	}
	if len(digest) != len(cp.Digest) {
		return 0, Checkpoint{}, fmt.Errorf("invalid checkpoint digest")
	}
	copy(cp.Digest[:], digest)
	return id, cp, nil
}

// Progress returns the zero checkpoint when this source has never been indexed.
func (s *Store) Progress(ctx context.Context, src Source) (Checkpoint, error) {
	_, cp, err := progress(ctx, s.db, src)
	return cp, err
}

// Apply advances one source atomically. BEGIN IMMEDIATE serializes the compare
// and write even across processes. If the commit result is uncertain, reload
// Progress before attempting the batch again.
func (s *Store) Apply(ctx context.Context, src Source, expected Checkpoint, b Batch) (Checkpoint, error) {
	if src.Provider == "" || src.Scope == "" || !filepath.IsAbs(src.Path) || filepath.Clean(src.Path) != src.Path {
		return Checkpoint{}, fmt.Errorf("expected provider, scope and absolute clean source path")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Checkpoint{}, err
	}
	defer tx.Rollback()
	id, current, err := progress(ctx, tx, src)
	if err != nil {
		return Checkpoint{}, err
	}
	if current != expected {
		return Checkpoint{}, ErrConflict
	}
	next := Checkpoint{Generation: current.Generation, Through: b.Through, Digest: b.Digest}
	start := current.Through
	switch b.Reset {
	case "":
		if b.Through <= start {
			return Checkpoint{}, fmt.Errorf("checkpoint did not advance")
		}
	case "source.replaced", "source.truncated", "source.rewritten":
		if current.Generation == 0 {
			return Checkpoint{}, fmt.Errorf("cannot reset a new source")
		}
		start = 0
	default:
		return Checkpoint{}, fmt.Errorf("unknown generation change")
	}
	if current.Generation == 0 {
		err = tx.QueryRowContext(ctx, "INSERT INTO sources(provider,scope,path) VALUES(?,?,?) RETURNING id",
			src.Provider, src.Scope, src.Path).Scan(&id)
		if err != nil {
			return Checkpoint{}, err
		}
	}
	if current.Generation == 0 || b.Reset != "" {
		next.Generation++
		_, err = tx.ExecContext(ctx, `INSERT INTO checkpoints(source_id,generation,reason,through,digest)
			VALUES(?,?,?,?,?)`, id, next.Generation, b.Reset, next.Through, next.Digest[:])
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE checkpoints SET through=?,digest=?
			WHERE source_id=? AND generation=?`, next.Through, next.Digest[:], id, next.Generation)
	}
	if err != nil {
		return Checkpoint{}, err
	}
	if err := insertEvents(ctx, tx, id, next.Generation, start, b); err != nil {
		return Checkpoint{}, err
	}
	if err := tx.Commit(); err != nil {
		return Checkpoint{}, err
	}
	return next, nil
}

func insertEvents(ctx context.Context, tx *sql.Tx, id, generation, start int64, b Batch) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO events
		(source_id,generation,offset,block,end_offset,kind,session_key,occurred_at,failed,inherited,request_offset,request_block)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	var prev Event
	for i, e := range b.Events {
		p := e.Position
		if p.Offset < start || e.End <= p.Offset || e.End > b.Through {
			return fmt.Errorf("event %d outside checkpoint boundaries", i)
		}
		if i > 0 && prev.Position.Offset == p.Offset {
			if prev.Position.Block+1 != p.Block || e.End != prev.End {
				return fmt.Errorf("inconsistent blocks in event %d", i)
			}
		} else if p.Block != 0 || p.Offset < prev.End {
			return fmt.Errorf("invalid record order at event %d", i)
		}
		if !allowedKind(e.Kind) {
			return fmt.Errorf("unsupported event kind at event %d", i)
		}
		if e.SessionKey != "" {
			if len(e.SessionKey) != 64 {
				return fmt.Errorf("invalid session key at event %d", i)
			}
			if _, err := hex.DecodeString(e.SessionKey); err != nil {
				return fmt.Errorf("invalid session key at event %d", i)
			}
		}
		var offset, block, recorded any
		if r := e.Request; r != nil {
			if e.Kind != "tool.result" || r.Offset > p.Offset || (r.Offset == p.Offset && r.Block >= p.Block) {
				return fmt.Errorf("invalid request reference at event %d", i)
			}
			offset, block = r.Offset, r.Block
		}
		if !e.OccurredAt.IsZero() {
			recorded = e.OccurredAt.UTC().Format(time.RFC3339Nano)
		}
		if _, err := stmt.ExecContext(ctx, id, generation, p.Offset, p.Block, e.End,
			e.Kind, e.SessionKey, recorded, e.Failed, e.Inherited, offset, block); err != nil {
			return err
		}
		prev = e
	}
	return nil
}

func allowedKind(kind string) bool {
	switch kind {
	case "message.user", "message.assistant", "tool.requested", "tool.result", "tool.started",
		"agent.communication", "agent.message", "api.error", "context.compacted", "hook.summary",
		"session.context", "session.metadata", "session.title", "turn.started", "turn.ended",
		"turn.interrupted", "usage.snapshot", "usage.reported", "record.ignored", "record.oversized",
		"record.invalid", "record.excess_blocks", "record.ownership_unknown", "record.unsupported":
		return true
	}
	return false
}
