package verify

import (
	"context"
	"errors"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Large summaries trade more sequential I/O for a bounded projection. The
// original event count, check expansion and record limits still apply.
const MaxLargeSourceBytes = 256 << 20

var (
	ErrIncompleteSummary = errors.New("incomplete or ambiguous verification source")
	ErrSummaryContent    = errors.New("retained verification content exceeds 32 MiB")
)

// ReadLargeSummary is for redacted summaries only. Keep every event, including
// ignored blocks (delegation references use their positions), but discard
// payloads the summary cannot consult. The normalizer always sees the original.
// Callers must check the file identity again after reading related sources.
func ReadLargeSummary(ctx context.Context, agent, path string, maxRecord int, scope string, parent bool, size int64) ([]observe.Event, int, error) {
	if agent != "codex" && agent != "claude" {
		return nil, 0, ErrIncompleteSummary
	}
	if size > MaxLargeSourceBytes {
		return nil, 0, ErrSourceBytes
	}
	r, err := observe.NewReader(path, maxRecord, observe.DefaultBatchBytes)
	if err != nil {
		return nil, 0, err
	}
	r.Freeze()
	n, err := observe.NewNormalizerWithOptions(agent, observe.NormalizerOptions{IncludeContent: true, Scope: scope})
	if err != nil {
		return nil, 0, err
	}
	defer n.Close()
	return readLarge(ctx, r, n, parent, size, MaxSourceBytes)
}

func readLarge(ctx context.Context, r observe.SourceReader, n *observe.Normalizer, parent bool, size int64, contentLimit int) ([]observe.Event, int, error) {
	var events []observe.Event
	retained := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		batch, err := r.ReadBatch()
		if err != nil {
			return nil, 0, err
		}
		if batch.Generation != 1 || batch.ReadThrough > size {
			return nil, 0, ErrIncompleteSummary
		}
		for _, record := range batch.Records {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if record.Diagnostic != "" {
				return nil, 0, ErrIncompleteSummary
			}
			block := n.Normalize(record, time.Now())
			if len(block) > MaxSourceEvents-len(events) {
				return nil, 0, ErrSourceEvents
			}
			for i := range block {
				e := &block[i]
				projectSummary(e, parent)
				retained += len(e.Content)
				if e.AgentReturn != nil {
					retained += len(e.AgentReturn.Content)
				}
				if e.Call != nil && e.Call.Request != nil {
					retained += len(e.Call.Request.Content)
				}
				if retained > contentLimit {
					return nil, 0, ErrSummaryContent
				}
			}
			events = append(events, block...)
		}
		if !batch.HasMore {
			if batch.ReadThrough != size || batch.Discarding || batch.PendingBytes != 0 || !handoffIdentity(events).valid {
				return nil, 0, ErrIncompleteSummary
			}
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			return events, retained, nil
		}
	}
}

func projectSummary(e *observe.Event, parent bool) {
	switch e.Kind {
	case "tool.requested", "agent.message":
		// Includes launch arguments and Codex final-answer envelopes.
	case "message.assistant":
		// Every child reply matters: an earlier identical answer can make
		// the terminal answer ambiguous. Parent prose is never compared.
		if parent {
			e.Content = ""
		}
	case "tool.result":
		if e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil {
			// Analyze may still link across a known-neutral record.
			return
		}
		q := e.Call.Request
		switch q.ToolName {
		case "Read", "Glob", "Grep", "Edit", "Write", "MultiEdit", "NotebookEdit", "apply_patch":
			// These results use structured fields, not their response bodies.
			e.Content = ""
		case "Bash", "exec_command", "functions.exec_command":
			// Revision comparison already refuses responses over 64 KiB.
			// Only discard these if the same check recognizer proves the
			// complete request cannot need output for an outcome.
			if len(e.Content) > maxRevisionOutput && q.ContentCaptured && !q.ContentClipped {
				request := *q
				request.Agent = e.Agent
				a := analysis{events: []observe.Event{request}, anchor: 1}
				a.request(0)
				if len(a.checks) == 0 && a.limit == nil {
					e.Content, e.ContentCaptured = "", false
				}
			}
		}
	default:
		// Claude notification text remains available via AgentReturn.
		e.Content = ""
	}
}
