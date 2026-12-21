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
const maxVerifyGroupEvents = 100000

// Fixed diagnostics only. These may be surfaced inside an agent session.
var (
	errSourceSize   = fmt.Errorf("one verification source exceeds %d MiB", verify.MaxSourceBytes>>20)
	errSourceEvents = fmt.Errorf("one verification source exceeds %d normalized events", verify.MaxSourceEvents)
	errGroupSize    = fmt.Errorf("combined verification exceeds %d MiB", maxVerifyGroupBytes>>20)
	errGroupEvents  = fmt.Errorf("combined verification exceeds %d events", maxVerifyGroupEvents)
	errGroupCount   = fmt.Errorf("too many related sessions (maximum %d)", maxVerifyRelated)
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
	var sources [][]observe.Event
	var seen []os.FileInfo
	var nBytes int64
	var nEvents int
	for i, f := range files {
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
		if info.Size() > verify.MaxSourceBytes {
			return nil, errSourceSize
		}
		if info.Size() > maxVerifyGroupBytes-nBytes {
			return nil, errGroupSize
		}
		events, err := verify.ReadSource(ctx, f.agent, f.path, maxRecord, scope)
		if errors.Is(err, verify.ErrSourceEvents) {
			return nil, errSourceEvents
		}
		if errors.Is(err, verify.ErrSourceBytes) {
			return nil, errSourceSize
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
	return sources, nil
}
