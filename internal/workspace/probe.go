package workspace

import (
	"context"
	"errors"
	"os"
	"strings"
)

func gapFor(err error, fallback string) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errOutputLimit):
		return "output_limit"
	case errors.Is(err, errFilterConfig):
		return "filter_config"
	}
	return fallback
}

func (t checkout) recheck(ctx context.Context, git gitClient, common os.FileInfo) error {
	if !t.unborn() && t.ref != "refs/heads/(detached)" && !t.detached {
		return t.validateRoot(ctx, git, common, true)
	}
	// An unborn HEAD cannot be resolved as a revision. For ambiguous
	// "(detached)" status labels check symbolic HEAD explicitly as well.
	ref, err := git.run(ctx, t.root, "symbolic-ref", "-q", "HEAD")
	if err != nil && !errors.Is(err, errGitMiss) {
		return err
	}
	if t.detached {
		if err == nil {
			return errInventory
		}
	} else if err != nil || string(ref) != t.ref+"\n" {
		return errInventory
	}

	oid, err := git.run(ctx, t.root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil && !errors.Is(err, errGitMiss) {
		return err
	}
	if t.unborn() {
		if err == nil {
			return errInventory
		}
	} else if err != nil || string(oid) != t.oid+"\n" {
		return errInventory
	}
	return t.validate(ctx, git, common)
}

func (t checkout) unborn() bool { return strings.Trim(t.oid, "0") == "" }

func (t checkout) matches(o observation) bool {
	branch := strings.TrimPrefix(t.ref, "refs/heads/")
	if t.detached {
		branch = "(detached)"
	}
	return o.branch == branch && o.initial == t.unborn() && (o.initial || o.oid == t.oid)
}

func (t checkout) status(ctx context.Context, git gitClient) (observation, error) {
	if err := checkFilters(ctx, git, t.root); err != nil {
		return observation{}, err
	}
	b, err := git.run(ctx, t.root, "status", "--porcelain=v2", "-z", "--branch", "--no-ahead-behind", "--no-renames", "--untracked-files=normal", "--ignore-submodules=dirty", "--")
	if err != nil {
		return observation{}, err
	}
	return parseStatus(b)
}

func (t checkout) probe(ctx context.Context, git gitClient, common os.FileInfo, comp comparison, paths bool) result {
	w := Worktree{Current: t.current, Head: "unknown", Locked: t.locked, Prunable: t.prunable, Gaps: []string{}}
	if paths {
		w.Path = w.label(t.root)
	}
	branch := strings.TrimPrefix(t.ref, "refs/heads/")
	finish := func(reason string) result {
		if reason != "" {
			w.Gaps = append(w.Gaps, reason)
		}
		w.classify()
		return result{w, t.root, branch}
	}
	if t.prunable {
		return finish("prunable")
	}
	if ctx.Err() != nil {
		return finish("timeout")
	}
	if t.physical == nil {
		return finish("unavailable")
	}
	if err := t.validate(ctx, git, common); err != nil {
		return finish(gapFor(err, "identity_changed"))
	}
	o, statusErr := t.status(ctx, git)
	if statusErr == nil && !t.matches(o) {
		return finish("identity_changed")
	}
	if err := t.recheck(ctx, git, common); err != nil {
		return finish(gapFor(err, "identity_changed"))
	}

	// HEAD can still be verified independently when contents are unavailable.
	if t.detached {
		w.Head = "detached"
	} else {
		w.Head = "branch"
		w.Branch = w.label(branch)
	}
	if t.unborn() {
		w.Head = "unborn"
		w.Gaps = append(w.Gaps, "unborn")
	} else {
		w.OID = &t.oid
	}
	if statusErr != nil {
		w.Gaps = append(w.Gaps, gapFor(statusErr, "status_unreadable"))
	} else {
		w.Changes = &o.changes
	}
	comp.measure(ctx, git, t.root, &w)
	if ctx.Err() != nil {
		w.Head, w.Branch, w.OID, w.Changes, w.Ahead, w.Behind = "unknown", nil, nil, nil, nil, nil
		return finish("timeout")
	}
	return finish("")
}
