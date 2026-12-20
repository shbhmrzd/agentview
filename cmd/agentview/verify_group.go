package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

const maxVerifyRelated = 32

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
		if info.Size() > verify.MaxSourceBytes || info.Size() > 64<<20-nBytes {
			return nil, fmt.Errorf("verification input exceeds 32 MiB per source or 64 MiB total")
		}
		events, err := verify.ReadSource(ctx, f.agent, f.path, maxRecord, scope)
		if err != nil {
			return nil, fmt.Errorf("cannot read source %d (check provider, limits and file access)", i+1)
		}
		nBytes += info.Size()
		nEvents += len(events)
		if nEvents > 100000 {
			return nil, fmt.Errorf("combined verification exceeds 100000 events")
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
