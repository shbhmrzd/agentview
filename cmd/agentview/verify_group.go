package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

const maxVerifyRelated = 32
const maxVerifyGroupBytes = 64 << 20
const maxLargeGroupBytes = 512 << 20
const maxVerifyGroupEvents = 100000

// Fixed diagnostics only. These may be surfaced inside an agent session.
var (
	errSourceSize      = fmt.Errorf("one verification source exceeds %d MiB", verify.MaxSourceBytes>>20)
	errSourceEvents    = fmt.Errorf("one verification source exceeds %d normalized events", verify.MaxSourceEvents)
	errGroupSize       = fmt.Errorf("combined verification exceeds %d MiB", maxVerifyGroupBytes>>20)
	errGroupEvents     = fmt.Errorf("combined verification exceeds %d events", maxVerifyGroupEvents)
	errGroupCount      = fmt.Errorf("too many related sessions (maximum %d)", maxVerifyRelated)
	errLargeSource     = fmt.Errorf("one verification source exceeds %d MiB", verify.MaxLargeSourceBytes>>20)
	errLargeGroup      = fmt.Errorf("combined verification exceeds %d MiB", maxLargeGroupBytes>>20)
	errGroupContent    = errors.New("retained verification content exceeds 64 MiB across sources")
	errLargeIncomplete = errors.New("incomplete source, unsupported identity, unrelated worker or analysis limit")
)

type verifyFile struct {
	agent, path string
}

func relatedFiles(agent string, specs []string) ([]verifyFile, error) {
	if len(specs) > maxVerifyRelated {
		return nil, fmt.Errorf("at most %d related sources are supported", maxVerifyRelated)
	}
	var result []verifyFile
	for _, spec := range specs {
		provider, path, ok := strings.Cut(spec, ":")
		if !ok {
			provider, path = agent, spec
		}
		if (provider != "claude" && provider != "codex") || path == "" {
			return nil, fmt.Errorf("--related requires [claude:|codex:]path")
		}
		result = append(result, verifyFile{provider, path})
	}
	return result, nil
}

// Bound the combined analysis separately from per-transcript limits. Never
// produce a partial report if one of the user's explicit inputs was skipped.
func readVerifyGroup(ctx context.Context, files []verifyFile, maxRecord int, scope string) ([][]observe.Event, error) {
	return readSummaryGroup(ctx, files, maxRecord, scope, false)
}

func readSummaryGroup(ctx context.Context, files []verifyFile, maxRecord int, scope string, large bool) ([][]observe.Event, error) {
	var sources [][]observe.Event
	var seen []os.FileInfo
	var nBytes int64
	var nEvents, retained int
	sourceLimit, groupLimit := int64(verify.MaxSourceBytes), int64(maxVerifyGroupBytes)
	sourceErr, groupErr := errSourceSize, errGroupSize
	if large {
		sourceLimit, groupLimit = verify.MaxLargeSourceBytes, maxLargeGroupBytes
		sourceErr, groupErr = errLargeSource, errLargeGroup
	}
	for i, f := range files {
		if large && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		info, err := os.Lstat(f.path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("source %d must be a readable regular file", i+1)
		}
		for _, old := range seen {
			if os.SameFile(info, old) {
				return nil, fmt.Errorf("source %d duplicates an earlier file", i+1)
			}
		}
		seen = append(seen, info)
		if info.Size() > sourceLimit {
			return nil, sourceErr
		}
		if info.Size() > groupLimit-nBytes {
			return nil, groupErr
		}
		var events []observe.Event
		if large {
			var size int
			events, size, err = verify.ReadLargeSummary(ctx, f.agent, f.path, maxRecord, scope, i == 0, info.Size())
			retained += size
			if retained > maxVerifyGroupBytes {
				return nil, errGroupContent
			}
			if errors.Is(err, verify.ErrIncompleteSummary) {
				return nil, errLargeIncomplete
			}
			if errors.Is(err, verify.ErrSummaryContent) {
				return nil, verify.ErrSummaryContent
			}
		} else {
			events, err = verify.ReadSource(ctx, f.agent, f.path, maxRecord, scope)
		}
		if errors.Is(err, verify.ErrSourceEvents) {
			return nil, errSourceEvents
		}
		if errors.Is(err, verify.ErrSourceBytes) {
			return nil, sourceErr
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read source %d (check provider, limits and file access)", i+1)
		}
		nBytes += info.Size()
		nEvents += len(events)
		if nEvents > maxVerifyGroupEvents {
			return nil, errGroupEvents
		}
		sources = append(sources, events)
	}
	for i, info := range seen {
		after, err := os.Lstat(files[i].path)
		if err != nil || !os.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
			return nil, fmt.Errorf("source %d changed while the group was being read, retry on stable snapshots", i+1)
		}
	}
	if large && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return sources, nil
}

func validateLargeSummary(ctx context.Context, report verifySummary) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if report.Parent.Gaps["analysis_limit"] > 0 {
		return errLargeIncomplete
	}
	for _, source := range report.Related {
		if source.Relationship != "child" || source.Gaps["analysis_limit"] > 0 {
			return errLargeIncomplete
		}
	}
	return nil
}
