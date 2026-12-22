// Package evidence evaluates scoped observations of delegated work.
package evidence

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
)

// Scope is a local namespace. Keys have meaning only within one scope.
type Scope string

// Key identifies a single occurrence. A retry has a new ID, even if
// the content is identical. A replaced source has a new generation.
type Key struct {
	Source     string
	Generation uint64
	ID         string
}

// Envelope describes an observation or an independently acquired link.
// ObservedSeq orders acquisition, not the actions of different agents.
// ContentID is an opaque identity supplied by the producer, not the payload.
type Envelope struct {
	Scope       Scope
	Key         Key
	ObservedSeq uint64
	Kind        string
	ContentID   string
}

type Boundary struct {
	Scope        Scope
	KnownThrough uint64
	MaxRecords   int
}

type Gap struct {
	Key    Key
	Reason string
}

type Snapshot struct {
	Boundary Boundary
	Records  []Envelope
	Gaps     []Gap
}

const maxRecords = 50_000

var (
	errBoundary = errors.New("invalid evidence boundary")
	errEnvelope = errors.New("invalid evidence envelope")
	errLimit    = errors.New("evidence record limit exceeded")
)

func compareKey(a, b Key) int {
	return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Generation, b.Generation), cmp.Compare(a.ID, b.ID))
}

func (k Key) valid() bool {
	return k.Generation > 0 && strings.TrimSpace(k.Source) != "" && strings.TrimSpace(k.ID) != ""
}

// SelectSnapshot selects the earliest acquisition of each visible occurrence.
// The budget counts in-scope acquisitions, including repeats. An ambiguous
// occurrence is never allowed back into the result by a later replay.
func SelectSnapshot(ctx context.Context, b Boundary, input []Envelope) (Snapshot, error) {
	return selectSnapshot(ctx, b, input, maxRecords)
}

func selectSnapshot(ctx context.Context, b Boundary, input []Envelope, ceiling int) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if strings.TrimSpace(string(b.Scope)) == "" || b.KnownThrough == 0 || b.MaxRecords < 1 || b.MaxRecords > ceiling {
		return Snapshot{}, errBoundary
	}
	var result Snapshot
	result.Boundary = b
	seen := make(map[Key]Envelope)
	count := 0
	for _, e := range input {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		// Only the fields necessary to partition input are required globally.
		if strings.TrimSpace(string(e.Scope)) == "" || e.ObservedSeq == 0 {
			return Snapshot{}, errEnvelope
		}
		if e.Scope != b.Scope || e.ObservedSeq > b.KnownThrough {
			continue
		}
		count++
		if count > b.MaxRecords {
			return Snapshot{}, errLimit
		}
		if !e.Key.valid() || strings.TrimSpace(e.Kind) == "" || strings.TrimSpace(e.ContentID) == "" {
			return Snapshot{}, errEnvelope
		}
		previous, ok := seen[e.Key]
		switch {
		case !ok:
			seen[e.Key] = e
		case previous.ObservedSeq == 0:
			// A zero sequence is reserved for quarantined identities.
		case previous.ContentID != e.ContentID || previous.Kind != e.Kind:
			seen[e.Key] = Envelope{}
			result.Gaps = append(result.Gaps, Gap{Key: e.Key, Reason: "identity_conflict"})
		case e.ObservedSeq < previous.ObservedSeq:
			seen[e.Key] = e
		}
	}
	for _, e := range seen {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if e.ObservedSeq != 0 {
			result.Records = append(result.Records, e)
		}
	}
	slices.SortFunc(result.Records, func(a, b Envelope) int {
		return cmp.Or(cmp.Compare(a.ObservedSeq, b.ObservedSeq), compareKey(a.Key, b.Key))
	})
	slices.SortFunc(result.Gaps, func(a, b Gap) int { return compareKey(a.Key, b.Key) })
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return result, nil
}
