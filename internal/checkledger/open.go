// Package checkledger records opt-in local verification attempts separately
// from transcript indexes. It never runs a command or stores command output.
package checkledger

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const filename = "checks.sqlite"

var (
	errPrivate = errors.New("local check history requires a private directory and regular private files")
	errStore   = errors.New("local check history unavailable or incompatible")
)

//go:embed schema.sql
var schema string

type Store struct{ db *sql.DB }

// Open creates a writer in a trusted, dedicated directory. Only call it
// after opt-in. History uses a separate read-only connection.
func Open(ctx context.Context, dir string) (*Store, error) {
	db, err := connect(ctx, dir, true)
	if err != nil {
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func checkFiles(dir string, write bool) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errPrivate
	}
	if write {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return errPrivate
		}
	}
	info, err := os.Lstat(dir)
	if !write && errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !owned(info) {
		return errPrivate
	}
	path := filepath.Join(dir, filename)
	// Use rollback journals. Reject WAL sidecars so a read never needs to
	// create shared memory. A leftover private journal can be crash recovery.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		side, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if suffix != "-journal" || err != nil || !privateFile(side) {
			return errPrivate
		}
	}
	if write {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			if f.Close() != nil {
				return errStore
			}
		} else if !errors.Is(err, os.ErrExist) {
			return errPrivate
		}
	}
	info, err = os.Lstat(path)
	if !write && errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	if err != nil || !privateFile(info) {
		return errPrivate
	}
	return nil
}

func privateFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && owned(info)
}

func connect(ctx context.Context, dir string, write bool) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkFiles(dir, write); err != nil {
		return nil, err
	}
	q := url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(2000)", "trusted_schema(OFF)"}}
	if write {
		q.Set("mode", "rw")
		q.Set("_txlock", "immediate")
		q.Add("_pragma", "synchronous(FULL)")
	} else {
		q.Add("_pragma", "query_only(ON)")
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, filename), RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errStore
	}
	db.SetMaxOpenConns(1)
	if !compatible(ctx, db, write) {
		db.Close()
		return nil, errStore
	}
	return db, nil
}

func compatible(ctx context.Context, db *sql.DB, write bool) bool {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var app, version int
	var journal string
	if tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal) != nil || journal != "delete" ||
		tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app) != nil ||
		tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version) != nil {
		return false
	}
	if write && app == 0 && version == 0 {
		var empty bool
		if tx.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&empty) != nil || !empty {
			return false
		}
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return false
		}
	} else if app != 0x4156434b || version != 1 {
		return false
	}
	return tx.Commit() == nil
}
