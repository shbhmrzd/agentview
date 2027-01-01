package checkledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	CI         = "make ci"
	Browser    = "npm run test:e2e"
	MaxHistory = 100
)

var (
	errInvalid = errors.New("invalid local check record or history query")
	ErrFinal   = errors.New("local check attempt already finalized or missing")
)

// Result keeps process status separate from reported test evidence. An empty
// After means the post-check inputs could not be observed, not that they match.
type Result struct {
	After       string
	State       string
	ExitCode    *int
	CICompleted bool
	Passed      int
}

// Entry without a result is unfinished. It does not establish process liveness.
type Entry struct {
	ID       int64
	Started  time.Time
	Before   string
	Finished time.Time
	Result   *Result
}

// Attempt is bound to the writer that committed the start. History readers
// cannot manufacture a completion from an old row ID.
type Attempt struct {
	store *Store
	id    int64
	scope string
}

func validTarget(root, scope string) bool {
	return filepath.IsAbs(root) && filepath.Clean(root) == root && (scope == CI || scope == Browser)
}

func validKey(key string) bool {
	if len(key) != 67 || !strings.HasPrefix(key, "v1:") {
		return false
	}
	for _, ch := range key[3:] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func (r Result) valid(scope string) bool {
	if r.After != "" && !validKey(r.After) {
		return false
	}
	switch r.State {
	case "exited":
		return r.ExitCode != nil && *r.ExitCode >= 0 && *r.ExitCode <= 255 &&
			(scope == CI && r.Passed == 0 ||
				scope == Browser && !r.CICompleted && r.Passed >= 0 && r.Passed <= 999999999)
	case "not_started", "interrupted", "timed_out", "output_limit", "incomplete":
		return r.ExitCode == nil && !r.CICompleted && r.Passed == 0
	}
	return false
}

// Start commits a single autocommit statement before returning. The caller
// must not start the command unless Start succeeded. Use the physical root
// for history lookup, and the fingerprint for comparing actual inputs.
func (s *Store) Start(ctx context.Context, root, scope, before string) (*Attempt, error) {
	if !validTarget(root, scope) || !validKey(before) {
		return nil, errInvalid
	}
	checkout := sha256.Sum256([]byte(root))
	row, err := s.db.ExecContext(ctx,
		`INSERT INTO attempts(checkout, scope, started, before_key) VALUES(?, ?, ?, ?)`,
		checkout[:], scope, time.Now().UnixMicro(), before)
	if err != nil {
		return nil, errStore
	}
	id, err := row.LastInsertId()
	if err != nil || id <= 0 {
		return nil, errStore
	}
	return &Attempt{store: s, id: id, scope: scope}, nil
}

// Finish atomically records the first completion only. An interrupted write
// leaves either the committed start or a complete result, never a partial pass.
func (a *Attempt) Finish(ctx context.Context, r Result) error {
	if !r.valid(a.scope) {
		return errInvalid
	}
	row, err := a.store.db.ExecContext(ctx, `UPDATE attempts
		SET finished=?, after_key=NULLIF(?, ''), state=?, exit_code=?, ci_marker=?, passed=?
		WHERE id=? AND finished IS NULL`,
		time.Now().UnixMicro(), r.After, r.State, r.ExitCode, r.CICompleted, r.Passed, a.id)
	if err != nil {
		return errStore
	}
	n, err := row.RowsAffected()
	if err != nil {
		return errStore
	}
	if n != 1 {
		return ErrFinal
	}
	return nil
}

// History returns newest starts first, including unfinished attempts. A
// missing ledger is empty history and never creates the directory or database.
func History(ctx context.Context, dir, root, scope string, limit int) ([]Entry, error) {
	if !validTarget(root, scope) || limit < 1 || limit > MaxHistory {
		return nil, errInvalid
	}
	db, err := connect(ctx, dir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	checkout := sha256.Sum256([]byte(root))
	rows, err := db.QueryContext(ctx, `SELECT id, started, before_key, finished,
		coalesce(after_key, ''), coalesce(state, ''), exit_code, ci_marker, passed
		FROM attempts WHERE checkout=? AND scope=? ORDER BY id DESC LIMIT ?`,
		checkout[:], scope, limit)
	if err != nil {
		return nil, errStore
	}
	defer rows.Close()
	entries := make([]Entry, 0, limit)
	for rows.Next() {
		var e Entry
		var r Result
		var started int64
		var finished sql.NullInt64
		if err := rows.Scan(&e.ID, &started, &e.Before, &finished, &r.After, &r.State,
			&r.ExitCode, &r.CICompleted, &r.Passed); err != nil {
			return nil, errStore
		}
		if !validKey(e.Before) || (finished.Valid && !r.valid(scope)) || (!finished.Valid && r != (Result{})) {
			return nil, errStore
		}
		e.Started = time.UnixMicro(started).UTC()
		if finished.Valid {
			e.Finished = time.UnixMicro(finished.Int64).UTC()
			e.Result = &r
		}
		entries = append(entries, e)
	}
	if rows.Err() != nil {
		return nil, errStore
	}
	return entries, nil
}
