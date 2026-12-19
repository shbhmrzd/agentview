// Package index stores local transcript metadata and restart checkpoints.
// Callers are responsible for verifying source continuity before appending.
package index

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

//go:embed schema.sql
var schema string

//go:embed v2.sql
var upgrade string

type Store struct {
	db *sql.DB
}

// Open creates a private index if absent. Never silently replace a database
// made by another program or a newer release.
func Open(ctx context.Context, dir string) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("index directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("index directory must be private and not a symlink")
	}
	path := filepath.Join(dir, "index.sqlite")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	info, err = os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("expected a private, regular index file")
	}

	// Configure every connection, including replacements after a failed write.
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "synchronous(FULL)"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initSchema(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		db.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("SQLite WAL unavailable, journal mode %q", mode)
	}
	return &Store{db: db}, nil
}

func initSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var app, version, objects int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return err
	}
	switch {
	case app == 0 && version == 0 && objects == 0:
		if _, err := tx.ExecContext(ctx, schema+upgrade); err != nil {
			return err
		}
	case app == 0x41564958 && version == 1:
		// Pre-CLI indexes have no tool or project metadata. Do not
		// backfill these from potentially changed sources.
		if _, err := tx.ExecContext(ctx, upgrade); err != nil {
			return err
		}
	case app != 0x41564958 || version != 2:
		return fmt.Errorf("unrecognized index or unsupported schema version %d", version)
	}
	// Existing v2 stores have the links already. Index only linked rows for
	// reverse lookups without changing the on-disk event format.
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS results_by_request
		ON events(source_id, generation, request_offset, request_block)
		WHERE request_offset IS NOT NULL`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.Close() }
