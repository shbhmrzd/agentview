package verify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Analyze needs both earlier checks and later edits. Refuse over-limit snapshots
// instead of reporting on a prefix that might omit a superseding result.
// ErrSourceEvents and ErrSourceBytes distinguish snapshot budgets from
// read failures without requiring callers to inspect diagnostic text.
var (
	ErrSourceEvents = errors.New("verification source exceeds event limit")
	ErrSourceBytes  = errors.New("verification source exceeds byte limit")
)

const (
	MaxSourceBytes  = 32 << 20
	MaxSourceEvents = 50_000
)

// ReadSource reads one explicit Claude or Codex file through the frozen inspect
// reader. The caller must obtain content opt-in. Returned events contain private
// messages and tool payloads needed to match handoffs. Only serialize reports.
func ReadSource(ctx context.Context, agent, path string, maxRecord int, scope string) ([]observe.Event, error) {
	return ReadSourceGuarded(ctx, agent, path, maxRecord, scope, nil)
}

// ReadSourceGuarded checks native record metadata before normalizing content.
// As with ReadSource, the caller must obtain content opt-in.
func ReadSourceGuarded(ctx context.Context, agent, path string, maxRecord int, scope string, guard func(observe.Record) error) ([]observe.Event, error) {
	if agent != "claude" && agent != "codex" {
		return nil, fmt.Errorf("verify supports --agent claude or codex")
	}
	norm, err := observe.NewNormalizerWithOptions(agent, observe.NormalizerOptions{IncludeContent: true, Scope: scope})
	if err != nil {
		return nil, err
	}
	defer norm.Close()
	info, _ := observe.LookupAdapter(agent)
	reader, err := observe.NewSourceReader(info, path, maxRecord)
	if err != nil {
		return nil, err
	}
	reader.Freeze()
	return readEventsGuarded(ctx, reader, norm, MaxSourceBytes, MaxSourceEvents, guard)
}

func readEvents(ctx context.Context, reader observe.SourceReader, norm *observe.Normalizer, maxBytes int64, maxEvents int) ([]observe.Event, error) {
	return readEventsGuarded(ctx, reader, norm, maxBytes, maxEvents, nil)
}

func readEventsGuarded(ctx context.Context, reader observe.SourceReader, norm *observe.Normalizer, maxBytes int64, maxEvents int, guard func(observe.Record) error) ([]observe.Event, error) {
	var events []observe.Event
	add := func(r observe.Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if guard != nil {
			if err := guard(r); err != nil {
				return err
			}
		}
		normalized := norm.Normalize(r, time.Now())
		if len(normalized) > maxEvents-len(events) {
			return fmt.Errorf("%w (%d normalized events)", ErrSourceEvents, maxEvents)
		}
		events = append(events, normalized...)
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := reader.ReadBatch()
		if err != nil {
			return nil, err
		}
		if batch.ReadThrough > maxBytes || batch.ReadThrough == maxBytes && batch.HasMore {
			return nil, fmt.Errorf("%w (%d bytes)", ErrSourceBytes, maxBytes)
		}
		for _, r := range batch.Records {
			if err := add(r); err != nil {
				return nil, err
			}
		}
		if !batch.HasMore {
			if batch.PendingBytes > 0 {
				if err := add(observe.Record{Source: reader.Location(), Diagnostic: "record.incomplete"}); err != nil {
					return nil, err
				}
			}
			return events, nil
		}
	}
}
