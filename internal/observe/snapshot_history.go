package observe

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrSnapshotSelection = errors.New("invalid snapshot selection")

// ReadSnapshotWindow validates one bounded replacement document. It does not
// use a JSONL reader or retain another observer's cursor/projection.
func ReadSnapshotWindow(ctx context.Context, root, path, agent string, options NormalizerOptions, maxRecord int) ([]Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	guard := Directory{root: root}
	if err := guard.safePath(path); err != nil {
		return nil, err
	}
	info, ok := LookupAdapter(agent)
	if !ok || info.InputFormat != "snapshot" || options.SnapshotWindow == nil {
		return nil, fmt.Errorf("a snapshot adapter and window are required")
	}
	n, err := NewNormalizerWithOptions(agent, options)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshotSelection, err)
	}
	defer n.Close()
	reader, err := NewSourceReader(info, path, maxRecord)
	if err != nil {
		return nil, err
	}
	reader.Freeze()
	batch, err := reader.ReadBatch()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var events []Event
	for _, record := range batch.Records {
		for _, event := range n.Normalize(record, time.Now()) {
			event.ObservationPhase = "snapshot_history"
			events = append(events, event)
		}
	}
	return events, nil
}
