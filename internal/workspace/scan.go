// Package workspace observes the registered checkouts of a local Git repository.
package workspace

import (
	"context"
	"path/filepath"
	"sync"
	"time"
)

type Options struct {
	Dir          string
	Base         string
	IncludePaths bool
	Fingerprint  bool
}

func Scan(ctx context.Context, opts Options) (Report, error) {
	git, err := newGit()
	if err != nil {
		return Report{}, err
	}
	return scan(ctx, opts, git, time.Now)
}

func scan(ctx context.Context, opts Options, git gitClient, now func() time.Time) (Report, error) {
	return scanWithCurrent(ctx, opts, git, now, nil)
}

func scanWithCurrent(ctx context.Context, opts Options, git gitClient, now func() time.Time, current **CurrentIdentity) (Report, error) {
	observed := now()
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Reserve the last three seconds for revalidating the current root.
	probes, stop := context.WithTimeout(deadline, 12*time.Second)
	defer stop()
	// Resolve the selected directory before cleaning away ".." following a symlink.
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Report{}, errInventory
	}
	dir, err = filepath.Abs(dir)
	if err != nil || directory(dir) == nil {
		return Report{}, errInventory
	}
	trees, common, err := discover(probes, git, dir)
	if err != nil {
		return Report{}, err
	}
	comp, err := pinnedBase(probes, git, dir, opts.Base)
	if err != nil {
		return Report{}, err
	}

	jobs := make(chan int, len(trees))
	for i := range trees {
		jobs <- i
	}
	close(jobs)
	results := make([]result, len(trees))
	var wg sync.WaitGroup
	for range min(4, len(trees)) {
		wg.Go(func() {
			for i := range jobs {
				// An expired probe produces a timeout row without starting Git.
				results[i] = trees[i].probe(probes, git, common, comp, opts.IncludePaths)
			}
		})
	}
	wg.Wait()
	stop()
	var identity *CurrentIdentity
	for i, t := range trees {
		if !t.current {
			continue
		}
		if t.validate(deadline, git, common) != nil {
			return Report{}, errInventory
		}
		if (current != nil || opts.Fingerprint) && results[i].row.Head != "unknown" {
			if root, err := filepath.EvalSymlinks(t.root); err == nil {
				identity = &CurrentIdentity{git: git, checkout: t, root: root, common: common}
			}
		}
	}
	if err := deadline.Err(); err != nil {
		return Report{}, err
	}
	report := assemble(observed, comp.base, results)
	if opts.Fingerprint {
		if len(report.Worktrees) == 0 || report.Worktrees[0].Changes == nil {
			return Report{}, errInputRead
		}
		report.InputFingerprint, err = identity.InputFingerprint(ctx)
		if err != nil {
			return Report{}, err
		}
	}
	if current != nil {
		*current = identity
	}
	return report, nil
}
