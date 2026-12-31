package workspace

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

var ErrInvalidBase = errors.New("use an existing full local ref under refs/heads/ or refs/remotes/")
var errBase = errors.New("cannot resolve local comparison base")

// The cache belongs to one scan and one immutable base. Key entries by
// commit, never by branch. Concurrent checkouts share a single calculation.
type comparison struct {
	cache *sync.Map
	base  Base
	gap   string
}

func validRef(ref string) bool {
	if rest, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return rest != ""
	}
	rest, ok := strings.CutPrefix(ref, "refs/remotes/")
	remote, name, split := strings.Cut(rest, "/")
	return ok && split && remote != "" && name != ""
}

func pinnedBase(ctx context.Context, git gitClient, dir, requested string) (comparison, error) {
	refs := []string{requested}
	if requested == "" {
		refs = []string{"refs/remotes/origin/main", "refs/heads/main"}
		b, err := git.run(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
		if err == nil {
			refs = append([]string{strings.TrimSuffix(string(b), "\n")}, refs...)
		} else if !errors.Is(err, errGitMiss) {
			return comparison{}, errBase
		}
	}
	for _, ref := range refs {
		if !validRef(ref) || strings.IndexByte(ref, 0) >= 0 {
			if requested == "" {
				return comparison{}, errBase
			}
			return comparison{}, ErrInvalidBase
		}
		if !utf8.ValidString(ref) {
			if requested != "" {
				return comparison{}, ErrInvalidBase
			}
			return comparison{gap: "metadata_encoding"}, nil
		}
		if _, err := git.run(ctx, dir, "check-ref-format", ref); err != nil {
			if requested != "" && errors.Is(err, errGitMiss) {
				return comparison{}, ErrInvalidBase
			}
			return comparison{}, errBase
		}
		// Resolve only an exact, locally available ref before constructing a range.
		if _, err := git.run(ctx, dir, "show-ref", "--verify", "--quiet", ref); err != nil {
			if errors.Is(err, errGitMiss) {
				if requested != "" {
					return comparison{}, ErrInvalidBase
				}
				continue
			}
			return comparison{}, errBase
		}
		value, err := git.run(ctx, dir, "show-ref", "--verify", "--hash", ref)
		if err != nil {
			return comparison{}, errBase
		}
		oid := strings.TrimSuffix(string(value), "\n")
		if !isCommitID(oid) {
			return comparison{}, errBase
		}
		kind, err := git.run(ctx, dir, "cat-file", "-t", oid)
		if err != nil {
			return comparison{}, errBase
		}
		if string(kind) != "commit\n" {
			if requested == "" {
				return comparison{}, errBase
			}
			return comparison{}, ErrInvalidBase
		}
		comp := comparison{cache: &sync.Map{}, base: Base{Ref: &ref, OID: &oid}}
		shallow, err := git.run(ctx, dir, "rev-parse", "--is-shallow-repository")
		switch {
		case err != nil:
			comp.gap = gapFor(err, "comparison_failed")
		case string(shallow) == "true\n":
			comp.gap = "shallow"
		case string(shallow) != "false\n":
			comp.gap = "comparison_failed"
		}
		return comp, nil
	}
	return comparison{gap: "missing_base"}, nil
}

func isCommitID(oid string) bool {
	return validOID(oid) && strings.Trim(oid, "0") != ""
}

func (c comparison) measure(ctx context.Context, git gitClient, dir string, w *Worktree) {
	if c.gap != "" {
		w.Gaps = append(w.Gaps, c.gap)
		return
	}
	if w.OID == nil {
		return
	}
	base, oid := *c.base.OID, *w.OID
	if base == oid {
		zero := 0
		w.Ahead, w.Behind = &zero, &zero
		return
	}
	calculate := sync.OnceValue(func() distance { return compareCommits(ctx, git, dir, base, oid) })
	if c.cache != nil {
		shared, _ := c.cache.LoadOrStore(oid, calculate)
		calculate = shared.(func() distance)
	}
	d := calculate()
	if d.gap != "" {
		w.Gaps = append(w.Gaps, d.gap)
		return
	}
	w.Ahead, w.Behind = &d.ahead, &d.behind
}

type distance struct {
	ahead, behind int
	gap           string
}

func compareCommits(ctx context.Context, git gitClient, dir, base, oid string) distance {
	out, err := git.run(ctx, dir, "rev-list", "--left-right", "--count", base+"..."+oid, "--")
	if err != nil {
		return distance{gap: gapFor(err, "comparison_failed")}
	}
	left, right, ok := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\t")
	a, ea := strconv.ParseUint(right, 10, strconv.IntSize-1)
	b, eb := strconv.ParseUint(left, 10, strconv.IntSize-1)
	// Equal tips were handled in measure. Two distinct commits cannot
	// both be reachable from one another.
	if !ok || ea != nil || eb != nil || a == 0 && b == 0 {
		return distance{gap: "comparison_failed"}
	}
	// If one side has no unique commits, its tip is reachable from the
	// other side. Only two nonempty sides can describe unrelated histories.
	if a > 0 && b > 0 {
		if _, err := git.run(ctx, dir, "merge-base", base, oid); err != nil {
			reason := gapFor(err, "comparison_failed")
			if errors.Is(err, errGitMiss) {
				reason = "unrelated"
			}
			return distance{gap: reason}
		}
	}
	return distance{ahead: int(a), behind: int(b)}
}
