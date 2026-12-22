package dashboard

import (
	"context"
	"errors"
	"fmt"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Each page rereads the selected file in an independent decoder. A cursor
// binds the page to a path and byte revision, but the initial page has no
// cursor, so always check against the exact snapshot approved by the user.
func (s *Server) revealRovo(ctx context.Context, session Session, previous string) (revealPage, error) {
	if session.Agent != "rovo" || session.CaptureMode != "snapshot_observation" ||
		session.ID != sourceID(session.Agent, session.Path) || session.SessionID == "" || session.SnapshotRevision == "" {
		return revealPage{}, errRevealChanged
	}
	events, err := s.snapshotPage(ctx, session, previous, true)
	if errors.Is(err, observe.ErrSnapshotSelection) {
		return revealPage{}, errRevealChanged
	}
	if err != nil || len(events) == 0 {
		return revealPage{}, errRevealUnavailable
	}
	boundary := events[0]
	switch boundary.Kind {
	case "snapshot.oversized":
		return revealPage{}, errRevealLimit
	case "snapshot.updated":
	case "snapshot.cursor_stale", "snapshot.cursor_invalid", "snapshot.unstable":
		return revealPage{}, errRevealChanged
	default:
		return revealPage{}, errRevealUnavailable
	}
	coverage := boundary.SnapshotCoverage
	if coverage == nil || coverage.Limit != maxSessionEvents ||
		boundary.SessionID != session.SessionID || boundary.Source.Revision != session.SnapshotRevision {
		return revealPage{}, errRevealChanged
	}
	page := revealPage{Events: []Entry{}, Previous: coverage.PreviousCursor}
	for _, event := range events[1:] {
		if event.SessionID != session.SessionID || event.Source.Revision != session.SnapshotRevision {
			return revealPage{}, errRevealChanged
		}
		if entry, ok := revealEntry(event); ok {
			page.Events = append(page.Events, entry)
		}
	}
	page.Coverage = fmt.Sprintf("Saved Rovo snapshot · %d visible events · %d earlier and %d later parts outside this window. Tool matching is limited to this window.",
		len(page.Events), coverage.OmittedBefore, coverage.OmittedAfter)
	return page, nil
}
