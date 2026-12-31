// Package localcheck supervises two fixed checks in a trusted checkout.
// It does not authorize execution: callers must obtain approval separately.
package localcheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

type Scope string

const (
	CI      Scope = "make ci"
	Browser Scope = "npm run test:e2e"
)

var errUnavailable = errors.New("local check or executable unavailable")

// Plan pins a directory, executable, fixed arguments and environment for preview.
// It is not a sandbox: either command can execute code supplied by the checkout.
type Plan struct {
	scope      Scope
	root       string
	executable string
	dir, file  os.FileInfo
	env        []string
}

func (p *Plan) Scope() Scope       { return p.scope }
func (p *Plan) Root() string       { return p.root }
func (p *Plan) Executable() string { return p.executable }

// Prepare never invokes a tool or reads project scripts.
func Prepare(root string, scope Scope) (*Plan, error) {
	var name string
	switch scope {
	case CI:
		name = "make"
	case Browser:
		name = "npm"
	default:
		return nil, errUnavailable
	}
	if !filepath.IsAbs(root) {
		return nil, errUnavailable
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, errUnavailable
	}
	dir, err := os.Stat(root)
	if err != nil || !dir.IsDir() {
		return nil, errUnavailable
	}
	// Relative PATH entries would resolve differently in the child process.
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(entry) {
			return nil, errUnavailable
		}
	}
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) {
		return nil, errUnavailable
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, errUnavailable
	}
	file, err := os.Stat(path)
	if err != nil || !file.Mode().IsRegular() {
		return nil, errUnavailable
	}
	env := []string{"LC_ALL=C", "NO_COLOR=1", "GIT_TERMINAL_PROMPT=0"}
	for _, name := range []string{"PATH", "HOME", "TMPDIR"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	if scope == Browser {
		// Playwright supports an explicit cache or "0" for a package-local install.
		if cache := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); cache != "" {
			if cache != "0" && !filepath.IsAbs(cache) {
				return nil, errUnavailable
			}
			env = append(env, "PLAYWRIGHT_BROWSERS_PATH="+cache)
		}
	} else if cache := os.Getenv("GOCACHE"); cache != "" {
		env = append(env, "GOCACHE="+cache)
	}
	return &Plan{scope: scope, root: root, executable: path, dir: dir, file: file, env: env}, nil
}

// Unchanged checks the launch plan, not repository contents or dependencies.
func (p *Plan) Unchanged() bool {
	if p == nil {
		return false
	}
	next, err := Prepare(p.root, p.scope)
	return err == nil && p.root == next.root && p.executable == next.executable &&
		os.SameFile(p.dir, next.dir) && os.SameFile(p.file, next.file) &&
		p.file.Mode() == next.file.Mode() && p.file.Size() == next.file.Size() &&
		p.file.ModTime().Equal(next.file.ModTime()) && slices.Equal(p.env, next.env)
}
