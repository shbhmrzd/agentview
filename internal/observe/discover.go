package observe

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// VisitJSONL inventories the selected root once without reading transcripts.
// Incomplete scans fail before the first visit. As with Directory.Run, the
// selected root is trusted and symlinks beneath it are skipped.
func VisitJSONL(ctx context.Context, agent, root string, visit func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if agent != "claude" && agent != "codex" {
		return fmt.Errorf("JSONL discovery supports claude and codex")
	}
	if visit == nil {
		return fmt.Errorf("a source visitor is required")
	}
	d, err := NewDirectory(DirectoryOptions{
		Agent: agent, Root: root, History: "all", Inspect: true, MaxRecordBytes: DefaultMaxRecordBytes,
	})
	if err != nil {
		return err
	}
	d.root, err = filepath.EvalSymlinks(d.root)
	if err != nil {
		return fmt.Errorf("cannot resolve directory: %w", err)
	}
	d.inventory = make(map[string]os.FileInfo)
	if err := d.scan(ctx, true, func(Event) error { return nil }); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.scanProblem != "" {
		return fmt.Errorf("incomplete directory coverage (%s)", d.scanProblem)
	}
	for _, path := range slices.Sorted(maps.Keys(d.inventory)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.safePath(path); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !os.SameFile(info, d.inventory[path]) {
			return fmt.Errorf("source changed during discovery")
		}
		if err := visit(path); err != nil {
			return err
		}
	}
	return ctx.Err()
}
