package index

import (
	"context"
	"os"
)

// Clear removes retained metadata in this store only. It never opens a
// provider file. Deleting rows is not a secure erasure guarantee.
func (s *Store) Clear(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM events; DELETE FROM checkpoints; DELETE FROM sources;"); err != nil {
		return err
	}
	return tx.Commit()
}

type Coverage struct {
	Sources     int `json:"sources"`
	Unavailable int `json:"unavailable"`
	SizeChanged int `json:"size_changed"`
	Replaced    int `json:"new_generations"`
	Gaps        int `json:"uninterpreted_records"`
}

// Coverage reports current-generation availability for the selected provider.
// File size is a hint only. Explicit prefix verification is separate.
func (s *Store) Coverage(ctx context.Context, provider string) (Coverage, error) {
	var c Coverage
	rows, err := s.db.QueryContext(ctx, `SELECT s.path, c.generation, c.through,
		(SELECT count(*) FROM events e WHERE e.source_id=s.id AND e.generation=c.generation
		 AND e.kind IN ('record.invalid','record.unsupported','record.oversized','record.ownership_unknown','record.excess_blocks'))
		FROM sources s JOIN checkpoints c ON c.source_id=s.id
		WHERE (?='' OR s.provider=?) AND c.generation=(SELECT max(generation) FROM checkpoints WHERE source_id=s.id)`, provider, provider)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var generation, through int64
		var gaps int
		if err := rows.Scan(&path, &generation, &through, &gaps); err != nil {
			return c, err
		}
		c.Sources++
		c.Gaps += gaps
		if generation > 1 {
			c.Replaced++
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			c.Unavailable++
		} else if info.Size() != through {
			c.SizeChanged++
		}
	}
	return c, rows.Err()
}

// A link can be verified against the current prefix only if the hit is still
// part of that generation. Archival metadata survives source replacement.
func (s *Store) VerifyHit(ctx context.Context, h Hit) error {
	cp, err := s.Progress(ctx, h.Source)
	if err != nil {
		return err
	}
	if cp.Generation != h.Generation || cp.Through != h.Through || cp.Digest != h.digest {
		return ErrConflict
	}
	return s.Verify(ctx, h.Source, cp)
}
