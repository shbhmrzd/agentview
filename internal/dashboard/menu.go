package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// This is a private pipe between a bundled observer and its parent process.
// Never serialize Session or Snapshot here: both contain private metadata.
type menuFrame struct {
	Version int        `json:"version"`
	URL     string     `json:"url"`
	Status  string     `json:"status"`
	Sources int        `json:"sources"`
	Count   int        `json:"count"`
	Undated int        `json:"undated"`
	Items   []menuItem `json:"items"`
}

type menuItem struct {
	Agent  string `json:"agent"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
	At     int64  `json:"at"`
}

const maxMenuItems = 5

// Bind the shortcut to the observed file incarnation and last failure. This
// is only a navigation hint. API authorization still requires the bearer.
func (s *Session) menuTarget() string {
	if (s.Agent != "codex" && s.Agent != "claude") || s.Metrics.FailureEvidence == 0 {
		return ""
	}
	return sourceID(s.ID, fmt.Sprintf("%s:%d:%d", s.ReaderID, s.Generation, s.Metrics.FailureEvidence))
}

func (s *Store) menu(now time.Time, roots int) menuFrame {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f := menuFrame{Version: 1, Status: "ready", Items: make([]menuItem, 0, maxMenuItems)}
	indexing := len(s.roots) < roots
	partial := s.diagnostics["dashboard.session_limit"] > 0
	unavailable := 0
	for _, r := range s.roots {
		switch r.Status {
		case "indexing":
			indexing = true
		case "unavailable":
			unavailable++
		case "watching":
		default:
			partial = true
		}
	}
	// Hold at most the five most recent sources, with stable tie breaking.
	type candidate struct {
		source *Session
		at     time.Time
	}
	recent := make([]candidate, 0, maxMenuItems+1)
	cutoff := now.Add(-24 * time.Hour)
	for _, v := range s.sessions {
		if v.Agent != "codex" && v.Agent != "claude" {
			continue
		}
		f.Sources++
		indexing = indexing || v.Status == "indexing"
		partial = partial || v.Status == "unavailable" || v.Status == "degraded" || v.Metrics.Partial
		if v.Metrics.FailureEvidence == 0 {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, v.Metrics.LastFailureAt)
		if err != nil || at.After(now) {
			f.Undated++
			continue
		}
		if at.Before(cutoff) {
			continue
		}
		f.Count++
		pos := 0
		for pos < len(recent) {
			prev := recent[pos]
			if at.After(prev.at) || (at.Equal(prev.at) && v.ID < prev.source.ID) {
				break
			}
			pos++
		}
		if pos < maxMenuItems {
			recent = slices.Insert(recent, pos, candidate{v, at})
			if len(recent) > maxMenuItems {
				recent = recent[:maxMenuItems]
			}
		}
	}
	switch {
	case indexing:
		f.Status = "indexing"
	case unavailable == roots:
		f.Status = "unavailable"
	case unavailable > 0 || partial:
		f.Status = "partial"
	}
	for _, r := range recent {
		kind := "other"
		switch r.source.Metrics.LastFailureKind {
		case "api.error":
			kind = "api"
		case "hook.summary":
			kind = "hook"
		case "tool.result":
			kind = "tool"
		}
		f.Items = append(f.Items, menuItem{Agent: r.source.Agent, Kind: kind, Target: r.source.menuTarget(), At: r.at.Unix()})
	}
	return f
}

func (s *Server) publishMenu(ctx context.Context, out io.Writer) error {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	encoder := json.NewEncoder(out)
	for {
		f := s.Store.menu(time.Now(), len(s.options.Roots))
		f.URL = s.URL()
		if err := encoder.Encode(f); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ServeCompanion always uses a fresh loopback port and metadata-only capture.
// The parent owns the private output pipe and cancels ctx on disconnect.
func ServeCompanion(ctx context.Context, roots []Root, out io.Writer) error {
	options := Options{Roots: roots, Poll: 2 * time.Second, MaxRecordBytes: observe.DefaultMaxRecordBytes}
	return serve(ctx, "127.0.0.1:0", options, out, true)
}
