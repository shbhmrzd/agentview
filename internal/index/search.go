package index

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Query combines exact metadata matches. Since is inclusive, Until exclusive.
// Either time bound excludes records without a source timestamp.
type Query struct {
	Provider, SessionKey, Kind, Tool, ProjectKey string
	FailuresOnly, IncludeArchived                bool
	Since, Until                                 time.Time
	Limit                                        int
}

type Hit struct {
	Source
	Event
	Generation int64    `json:"generation"`
	Through    int64    `json:"through"`
	Archived   bool     `json:"archived"`
	digest     [32]byte // detect a clear and rebuild at the same generation and offset
}

// Use checkpoints to determine the active generation. Even a replacement
// containing only blank lines supersedes every previous generation.
const archived = `EXISTS (SELECT 1 FROM checkpoints newer
	WHERE newer.source_id = e.source_id AND newer.generation > e.generation)`

const selectHits = `SELECT s.provider, s.scope, s.path, e.generation, c.through, c.digest, ` + archived + `,
	e.offset, e.block, e.end_offset, e.kind, e.session_key, e.tool, e.project_key,
	e.occurred_at, e.failed, e.inherited, e.request_offset, e.request_block
	FROM events e JOIN sources s ON s.id = e.source_id
	JOIN checkpoints c ON c.source_id = e.source_id AND c.generation = e.generation`

// Search returns the newest recorded events first, then events with no time.
// Physical positions break ties deterministically within this index.
func (s *Store) Search(ctx context.Context, q Query) ([]Hit, error) {
	if q.Limit < 1 || q.Limit > 500 {
		return nil, fmt.Errorf("search limit must be between 1 and 500")
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until) {
		return nil, fmt.Errorf("since must precede until")
	}
	query := selectHits + " WHERE 1"
	var args []any
	if !q.IncludeArchived {
		query += " AND NOT " + archived
	}
	if q.FailuresOnly {
		query += " AND e.failed = 1"
	}
	for _, f := range []struct{ column, value string }{
		{"s.provider", q.Provider}, {"e.session_key", q.SessionKey},
		{"e.kind", q.Kind}, {"e.tool", strings.ToLower(q.Tool)}, {"e.project_key", q.ProjectKey},
	} {
		if f.value != "" {
			query += " AND " + f.column + " = ?"
			args = append(args, f.value)
		}
	}
	if !q.Since.IsZero() {
		query += " AND e.occurred_at >= ?"
		args = append(args, q.Since.UTC().Format(recordedFormat))
	}
	if !q.Until.IsZero() {
		query += " AND e.occurred_at < ?"
		args = append(args, q.Until.UTC().Format(recordedFormat))
	}
	query += ` ORDER BY e.occurred_at DESC, e.source_id, e.generation DESC,
		e.offset DESC, e.block DESC LIMIT ?`
	return s.hits(ctx, query, append(args, q.Limit)...)
}

// Context returns the stored anchor, up to radius events on each side and
// its paired request or result, once each in source order.
func (s *Store) Context(ctx context.Context, h Hit, radius int) ([]Hit, error) {
	if radius < 0 || radius > 100 {
		return nil, fmt.Errorf("context radius must be between 0 and 100")
	}
	hits, err := s.hits(ctx, contextQuery, h.Provider, h.Scope, h.Path, h.Generation,
		h.Position.Offset, h.Position.Block, radius, radius)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, sql.ErrNoRows
	}
	// Never attribute a newly indexed result to a previously verified hit.
	// Every context row belongs to the same source and generation.
	if hits[0].Through != h.Through || hits[0].Archived != h.Archived || hits[0].digest != h.digest {
		return nil, ErrConflict
	}
	return hits, nil
}

// Read both directions in one snapshot. Two references are enough to
// reject an ambiguous reverse link. Force the partial index because SQLite
// can otherwise prefer scanning the entire generation for an absent result.
const contextQuery = `WITH anchor AS (
		SELECT e.* FROM sources s JOIN events e ON e.source_id = s.id
		WHERE s.provider = ? AND s.scope = ? AND s.path = ?
			AND e.generation = ? AND e.offset = ? AND e.block = ?
	), earlier AS (
		SELECT e.offset, e.block FROM anchor a JOIN events e USING (source_id, generation)
		WHERE (e.offset, e.block) < (a.offset, a.block)
		ORDER BY e.offset DESC, e.block DESC LIMIT ?
	), later AS (
		SELECT e.offset, e.block FROM anchor a JOIN events e USING (source_id, generation)
		WHERE (e.offset, e.block) > (a.offset, a.block)
		ORDER BY e.offset, e.block LIMIT ?
	), results AS (
		SELECT r.offset, r.block FROM anchor a CROSS JOIN events r INDEXED BY results_by_request
		WHERE a.kind = 'tool.requested' AND r.source_id = a.source_id AND r.generation = a.generation
			AND r.request_offset = a.offset AND r.request_block = a.block
			AND r.kind = 'tool.result' AND r.session_key = a.session_key
		LIMIT 2
	), positions AS (
		SELECT offset, block FROM anchor
		UNION SELECT offset, block FROM earlier
		UNION SELECT offset, block FROM later
		UNION SELECT request_offset, request_block FROM anchor WHERE request_offset IS NOT NULL
		UNION SELECT offset, block FROM results WHERE (SELECT count(*) FROM results) = 1
	)
	` + selectHits + `
	WHERE (e.source_id, e.generation, e.offset, e.block) IN (
		SELECT a.source_id, a.generation, p.offset, p.block FROM anchor a CROSS JOIN positions p
	)
	ORDER BY e.offset, e.block`

func (s *Store) hits(ctx context.Context, query string, args ...any) ([]Hit, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []Hit{}
	for rows.Next() {
		var h Hit
		var digest []byte
		var occurred sql.NullString
		var offset sql.NullInt64
		var block sql.Null[int]
		if err := rows.Scan(&h.Provider, &h.Scope, &h.Path, &h.Generation, &h.Through, &digest, &h.Archived,
			&h.Position.Offset, &h.Position.Block, &h.End, &h.Kind, &h.SessionKey, &h.Tool, &h.ProjectKey,
			&occurred, &h.Failed, &h.Inherited, &offset, &block); err != nil {
			return nil, err
		}
		if len(digest) != len(h.digest) {
			return nil, fmt.Errorf("invalid indexed digest")
		}
		copy(h.digest[:], digest)
		if occurred.Valid {
			h.OccurredAt, err = time.Parse(time.RFC3339Nano, occurred.String)
			if err != nil {
				return nil, fmt.Errorf("invalid indexed timestamp: %w", err)
			}
		}
		if offset.Valid && block.Valid {
			h.Request = &Position{Offset: offset.Int64, Block: block.V}
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
