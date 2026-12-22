package workspace

import (
	"context"
	"os"
	"time"
)

// CurrentIdentity retains the checkout observed by a scan for a later evidence
// join. An identity check covers the worktree, common Git directory, ref and
// commit. It does not compare working-tree contents.
type CurrentIdentity struct {
	git      gitClient
	checkout checkout
	root     string
	common   os.FileInfo
}

// ScanCurrent returns a fresh report and its current checkout identity. A
// successful report can have a nil identity when HEAD could not be observed.
func ScanCurrent(ctx context.Context, opts Options) (Report, *CurrentIdentity, error) {
	git, err := newGit()
	if err != nil {
		return Report{}, nil, err
	}
	var current *CurrentIdentity
	report, err := scanWithCurrent(ctx, opts, git, time.Now, &current)
	if err != nil {
		return Report{}, nil, err
	}
	return report, current, nil
}

// Root returns the physical worktree root for matching provider metadata.
func (c *CurrentIdentity) Root() string { return c.root }

// OID returns the observed commit, or an empty string for an unborn branch.
func (c *CurrentIdentity) OID() string {
	if c.checkout.unborn() {
		return ""
	}
	return c.checkout.oid
}

// Unchanged reprobes the original checkout against the scan.
func (c *CurrentIdentity) Unchanged(ctx context.Context) bool {
	deadline, cancel := context.WithTimeout(ctx, gitProcessTimeout)
	defer cancel()
	return os.SameFile(c.checkout.physical, directory(c.root)) &&
		c.checkout.recheck(deadline, c.git, c.common) == nil &&
		os.SameFile(c.checkout.physical, directory(c.root))
}
