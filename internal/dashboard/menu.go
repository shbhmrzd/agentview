package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// This is a private pipe between a bundled observer and its parent process.
// Never serialize Session or Snapshot here: both contain private metadata.
type menuFrame struct {
	RevealKey string         `json:"reveal_key,omitempty"`
	Review    *reviewCommand `json:"review,omitempty"`
	Version   int            `json:"version"`
	URL       string         `json:"url"`
	Status    string         `json:"status"`
	Sources   int            `json:"sources"`
	Count     int            `json:"count"`
	Undated   int            `json:"undated"`
	Items     []menuItem     `json:"items"`
	Inbox     []inboxItem    `json:"inbox"`
	Omitted   int            `json:"omitted"`
}

type menuItem struct {
	Agent  string `json:"agent"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
	At     int64  `json:"at"`
}

type inboxItem struct {
	menuItem
	ID     string `json:"id"`
	Source string `json:"source"`
	Live   bool   `json:"live"`
	Worker bool   `json:"worker"`
}

const (
	maxMenuItems  = 5
	maxInboxItems = 200
	inboxWindow   = 7 * 24 * time.Hour
	alertWindow   = 5 * time.Minute
)

// Freeze the ordered record fingerprint at the failure. Reader IDs and local
// generations change on restart. The prefix, position and block distinguish a
// rewrite or retry, even if the source reports the same failure time. Never
// send the raw fingerprint, path, session ID or tool result to the desktop.
func (s *Session) rememberFailure(e observe.Event) {
	s.inboxID, s.inboxUpdate = "", false
	if (e.Agent != "codex" && e.Agent != "claude") || e.Source.Kind != "jsonl" || e.PartialRecord || s.records == (recordFingerprint{}) {
		return
	}
	s.inboxID = sourceID(s.ID, fmt.Sprintf("failure-v1:%x:%d:%d:%s", s.records, e.Source.Offset, e.Source.BlockIndex, e.Kind))
	// Never promote replayed or newly discovered history to a live alert.
	s.inboxUpdate = e.ObservationPhase == "update"
}

type menuCandidate struct {
	source *Session
	at     time.Time
}

// Keep both projections bounded even when scanning the store's full inventory.
func newest(rows []menuCandidate, next menuCandidate, limit int) []menuCandidate {
	pos, _ := slices.BinarySearchFunc(rows, next, func(a, b menuCandidate) int {
		if order := b.at.Compare(a.at); order != 0 {
			return order
		}
		return strings.Compare(a.source.ID, b.source.ID)
	})
	if pos >= limit {
		return rows
	}
	rows = slices.Insert(rows, pos, next)
	return rows[:min(len(rows), limit)]
}

func (r menuCandidate) item() menuItem {
	kind := "other"
	switch r.source.Metrics.LastFailureKind {
	case "api.error":
		kind = "api"
	case "hook.summary":
		kind = "hook"
	case "tool.result":
		kind = "tool"
	}
	return menuItem{Agent: r.source.Agent, Kind: kind, Target: r.source.menuTarget(), At: r.at.Unix()}
}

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
	f := menuFrame{Version: 1, Status: "ready"}
	indexing := len(s.roots) < roots
	partial := s.diagnostics["dashboard.session_limit"] > 0
	unavailable, missing := 0, 0
	for _, r := range s.roots {
		switch r.Status {
		case "indexing":
			indexing = true
		case "unavailable":
			unavailable++
		case "missing":
			missing++
		case "watching":
		default:
			partial = true
		}
	}
	recent := make([]menuCandidate, 0, maxMenuItems+1)
	inbox := make([]menuCandidate, 0, maxInboxItems+1)
	cutoff := now.Add(-24 * time.Hour)
	oldest := now.Add(-inboxWindow)
	for _, v := range s.sessions {
		if v.Agent == "rovo" {
			// Saved snapshots belong in the dashboard inventory. They have
			// no append-only update evidence for inbox items or alerts.
			f.Sources++
			indexing = indexing || v.Status == "indexing"
			partial = partial || v.Status == "unavailable" || v.Status == "degraded"
			continue
		}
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
		if !at.Before(cutoff) {
			f.Count++
			recent = newest(recent, menuCandidate{v, at}, maxMenuItems)
		}
		if at.Before(oldest) {
			continue
		}
		// During indexing this may still be an earlier failure in a long
		// transcript. Don't replace a persisted row until caught up.
		if !v.inboxReady || v.Status != "watching" || v.inboxID == "" {
			f.Omitted++
			continue
		}
		if len(inbox) == maxInboxItems {
			f.Omitted++
		}
		inbox = newest(inbox, menuCandidate{v, at}, maxInboxItems)
	}
	switch {
	case indexing:
		f.Status = "indexing"
	case unavailable+missing == roots:
		f.Status = "unavailable"
	case unavailable > 0 || partial:
		f.Status = "partial"
	}
	f.Items = make([]menuItem, len(recent))
	for i, r := range recent {
		f.Items[i] = r.item()
	}
	f.Inbox = make([]inboxItem, len(inbox))
	for i, r := range inbox {
		f.Inbox[i] = inboxItem{
			menuItem: r.item(), ID: r.source.inboxID, Source: r.source.ID,
			Live:   r.source.inboxUpdate && now.Sub(r.at) <= alertWindow,
			Worker: r.source.Context.ParentThreadID != "",
		}
	}
	return f
}

func (s *Server) publishMenu(ctx context.Context, out io.Writer) error {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	encoder := json.NewEncoder(out)
	var request *reviewRequest
	for {
		f := s.Store.menu(time.Now(), len(s.options.Roots))
		f.URL = s.URL()
		f.RevealKey = s.revealKey
		if request != nil {
			f.Review = s.reviews.command(request, f.Inbox)
			request = nil
		}
		if err := encoder.Encode(f); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case request = <-s.reviews.requests:
		case <-ticker.C:
		}
	}
}

// ServeCompanion always uses a fresh loopback port and metadata-only capture.
// Closing the private input pipe cancels the observer, even on parent death.
func ServeCompanion(ctx context.Context, roots []Root, parent io.Reader, out io.Writer) error {
	options := Options{Roots: roots, Poll: 2 * time.Second, MaxRecordBytes: observe.DefaultMaxRecordBytes}
	return serve(ctx, "127.0.0.1:0", options, out, parent)
}

// A desktop session link must wait for all folders for its provider. The
// observer starts a goroutine per root, so even an absent first frame counts.
func desktopIndexing(configured []Root, snapshot Snapshot) map[string]bool {
	pending := make(map[string]bool)
	seen := make(map[[2]string]bool)
	for _, root := range snapshot.Roots {
		seen[[2]string{root.Agent, root.Path}] = true
		if root.Status == "indexing" {
			pending[root.Agent] = true
		}
	}
	for _, root := range configured {
		if !seen[[2]string{root.Agent, root.Path}] {
			pending[root.Agent] = true
		}
	}
	for i := range snapshot.Sessions {
		if snapshot.Sessions[i].Status == "indexing" {
			pending[snapshot.Sessions[i].Agent] = true
		}
	}
	return pending
}
