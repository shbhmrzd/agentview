package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var errInventory = errors.New("cannot verify the current Git worktree and its registry")

type checkout struct {
	registration
	physical os.FileInfo
	current  bool
}

func directory(path string) os.FileInfo {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return nil
	}
	return info
}

func resolveDir(ctx context.Context, git gitClient, dir string, args ...string) (string, os.FileInfo, error) {
	b, err := git.run(ctx, dir, append([]string{"rev-parse"}, args...)...)
	if err != nil {
		return "", nil, err
	}
	path, ok := strings.CutSuffix(string(b), "\n")
	if !ok || !filepath.IsAbs(path) {
		return "", nil, errInventory
	}
	info := directory(path)
	if info == nil {
		return "", nil, errInventory
	}
	return path, info, nil
}

func discover(ctx context.Context, git gitClient, dir string) ([]checkout, os.FileInfo, error) {
	top, root, err := resolveDir(ctx, git, dir, "--show-toplevel")
	if err != nil {
		return nil, nil, errInventory
	}
	_, common, err := resolveDir(ctx, git, dir, "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, nil, errInventory
	}
	_, admin, err := resolveDir(ctx, git, dir, "--absolute-git-dir")
	if err != nil {
		return nil, nil, errInventory
	}
	raw, err := git.run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, nil, errInventory
	}
	regs, err := parseWorktrees(raw)
	if err != nil {
		return nil, nil, errInventory
	}

	var trees []checkout
	found := false
	for i, reg := range regs {
		if reg.bare {
			continue
		}
		if len(trees) >= 256 {
			return nil, nil, errInventory
		}
		physical := directory(reg.root)
		// An initialized submodule can list its administrative directory first.
		if i == 0 && os.SameFile(common, admin) && os.SameFile(physical, admin) {
			reg.root, physical = top, root
		}
		for _, other := range trees {
			if reg.root == other.root || os.SameFile(other.physical, physical) {
				return nil, nil, errInventory
			}
		}
		current := os.SameFile(root, physical)
		if current && reg.prunable {
			return nil, nil, errInventory
		}
		found = found || current
		trees = append(trees, checkout{reg, physical, current})
	}
	if !found {
		return nil, nil, errInventory
	}
	return trees, common, nil
}

// Checking the prefix prevents Git from silently discovering a parent repo
// when the metadata of a nested checkout disappears.
func (t checkout) validate(ctx context.Context, git gitClient, common os.FileInfo) error {
	return t.validateRoot(ctx, git, common, false)
}

// Re-read the commit and full ref in the same process that rechecks
// the physical root. Match the suffix to preserve newlines in the path.
func (t checkout) validateRoot(ctx context.Context, git gitClient, common os.FileInfo, checkHead bool) error {
	if !os.SameFile(t.physical, directory(t.root)) {
		return errInventory
	}
	args := []string{"rev-parse", "--is-inside-work-tree", "--show-prefix", "--path-format=absolute", "--git-common-dir"}
	suffix := "\n"
	if checkHead {
		ref := t.ref
		args = append(args, "HEAD", "--symbolic-full-name", "HEAD", "--")
		suffix += t.oid + "\n" + ref + "\n--\n"
	}
	b, err := git.run(ctx, t.root, args...)
	if err != nil {
		return err
	}
	path, ok := strings.CutPrefix(string(b), "true\n\n")
	path, lf := strings.CutSuffix(path, suffix)
	if !ok || !lf || !filepath.IsAbs(path) || !os.SameFile(common, directory(path)) || !os.SameFile(t.physical, directory(t.root)) {
		return errInventory
	}
	return nil
}
