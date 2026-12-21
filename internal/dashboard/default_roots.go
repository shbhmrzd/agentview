package dashboard

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"
)

// Resolve the existing prefix of an implicit root even before a provider
// creates its session directory. Watchers and history must agree on its path.
func resolveRoot(path string, wait bool) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if wait && errors.Is(err, fs.ErrNotExist) && parent != path {
		return filepath.Join(resolveRoot(parent, true), filepath.Base(path))
	}
	return path
}

// An absent default location is normal. Never create it or repeatedly
// report it as an error. Once present, the directory observer owns rescans.
func (s *Server) awaitRoot(ctx context.Context, root Root) bool {
	var ticker *time.Ticker
	for {
		current, err := filepath.EvalSymlinks(root.Path)
		switch {
		case err == nil && current == root.Path:
			return true
		case errors.Is(err, fs.ErrNotExist):
			if ticker == nil {
				root.Status, root.Detail = "missing", "Waiting for the session directory to be created."
				s.Store.SetRoot(root)
				ticker = time.NewTicker(s.options.Poll)
				defer ticker.Stop()
			}
		default:
			// A new symlink could redirect a watcher to an unrelated store
			// or start a second reader for a directory already being watched.
			root.Status, root.Detail = "unavailable", "Session directory changed or is inaccessible. Check the location and restart the observer."
			s.Store.SetRoot(root)
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}
