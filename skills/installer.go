// Package skills manages explicitly requested user installations. It does not
// run an agent or modify its settings, permissions or session files.
package skills

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

const name = "agentview-verify"

//go:embed agentview-verify/SKILL.md
var instructions string

//go:embed agentview-verify/agents/openai.yaml
var metadata string

type entry struct {
	path string
	body string // empty for a directory
}

// Install creates a new skill, or reports an identical copy as unchanged.
func Install(agent string) (path string, changed bool, err error) {
	return update(agent, true)
}

// Uninstall removes only an exact copy of this version's package.
func Uninstall(agent string) (path string, changed bool, err error) {
	return update(agent, false)
}

// Status inspects an agent's skill installation without modifying any files.
// State is one of: "current", "outdated", "not_installed", or "invalid".
func Status(agent string) (path, state string) {
	var base string
	var entries []entry
	switch agent {
	case "claude":
		base = os.Getenv("CLAUDE_CONFIG_DIR")
	case "codex":
		entries = []entry{{"agents", ""}, {"agents/openai.yaml", metadata}}
	default:
		return "", "invalid"
	}
	entries = append(entries, entry{"SKILL.md", instructions})
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "invalid"
		}
		config := ".claude"
		if agent == "codex" {
			config = ".agents"
		}
		base = filepath.Join(home, config)
	}
	if !filepath.IsAbs(base) {
		return "", "invalid"
	}
	base = filepath.Clean(base)
	path = filepath.Join(base, "skills", name)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, "not_installed"
	}
	if err != nil || !info.IsDir() {
		return path, "invalid"
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return path, "invalid"
	}
	defer root.Close()
	if matches(root, entries) {
		return path, "current"
	}
	return path, "outdated"
}

func update(agent string, install bool) (string, bool, error) {
	var base string
	var entries []entry
	switch agent {
	case "claude":
		base = os.Getenv("CLAUDE_CONFIG_DIR")
	case "codex":
		entries = []entry{{"agents", ""}, {"agents/openai.yaml", metadata}}
	default:
		return "", false, fmt.Errorf("expected claude or codex")
	}
	// Create SKILL.md last so a missing companion file can't activate a skill.
	entries = append(entries, entry{"SKILL.md", instructions})
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false, err
		}
		config := ".claude"
		if agent == "codex" {
			config = ".agents"
		}
		base = filepath.Join(home, config)
	}
	if !filepath.IsAbs(base) {
		return "", false, fmt.Errorf("skill installation requires an absolute configuration path")
	}
	// Lstat and Join must inspect the same path, including a trailing slash.
	base = filepath.Clean(base)
	dir := filepath.Join(base, "skills")
	path := filepath.Join(dir, name)
	for _, p := range []string{base, dir} {
		if install {
			if err := os.MkdirAll(p, 0700); err != nil {
				return path, false, err
			}
		}
		info, err := os.Lstat(p)
		if !install && errors.Is(err, fs.ErrNotExist) {
			return path, false, nil
		}
		if err != nil {
			return path, false, err
		}
		if !info.IsDir() {
			return path, false, fmt.Errorf("expected a real directory at %q", p)
		}
	}
	info, err := os.Lstat(path)
	if install && errors.Is(err, fs.ErrNotExist) {
		// Prepare outside the discovery directory. A failed write cannot
		// expose a partial SKILL.md, and a new attempt can start cleanly.
		staged, err := os.MkdirTemp(base, ".agentview-verify-*")
		if err != nil {
			return path, false, err
		}
		if err := populate(staged, entries); err != nil {
			return path, false, errors.Join(err, os.RemoveAll(staged))
		}
		if err := os.Rename(staged, path); err != nil {
			return path, false, errors.Join(err, os.RemoveAll(staged))
		}
		return path, true, nil
	}
	if !install && errors.Is(err, fs.ErrNotExist) {
		return path, false, nil
	}
	if err != nil {
		return path, false, err
	}
	if !info.IsDir() {
		return path, false, fmt.Errorf("expected a real skill directory at %q", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return path, false, err
	}
	defer root.Close()
	if !matches(root, entries) {
		return path, false, fmt.Errorf("existing skill at %q differs from this package. Preserve your changes and move it aside first", path)
	}
	if install {
		return path, false, nil
	}
	// Remove the package from discovery in one step. Do not recursively
	// delete a user directory or leave a broken skill behind on error.
	temp, err := os.MkdirTemp(base, ".agentview-verify-*")
	if err != nil {
		return path, false, err
	}
	saved := filepath.Join(temp, name)
	if err := os.Rename(path, saved); err != nil {
		return path, false, errors.Join(err, os.Remove(temp))
	}
	if err := removeSaved(root, saved, entries); err != nil {
		return path, true, fmt.Errorf("skill disabled. Inspect remaining files in %q: %w", temp, err)
	}
	return path, true, os.Remove(temp)
}

func removeSaved(root *os.Root, saved string, entries []entry) error {
	before, err := root.Stat(".")
	if err != nil {
		return err
	}
	after, err := os.Lstat(saved)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || !matches(root, entries) {
		return errors.New("skill changed during removal")
	}
	for _, e := range slices.Backward(entries) {
		if err := root.Remove(e.path); err != nil {
			return err
		}
	}
	return os.Remove(saved)
}

func populate(path string, entries []entry) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, e := range entries {
		if e.body == "" {
			if err := root.Mkdir(e.path, 0700); err != nil {
				return err
			}
			continue
		}
		f, err := root.OpenFile(e.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, writeErr := f.WriteString(e.body)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// Match the entire tree before removing anything, including unrecognized
// files. WalkDir does not descend through symlinks.
func matches(root *os.Root, entries []entry) bool {
	seen := 0
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		i := slices.IndexFunc(entries, func(e entry) bool { return e.path == path })
		if i < 0 {
			return fs.ErrExist
		}
		seen++
		want := entries[i].body
		if want == "" && d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || want == "" || !info.Mode().IsRegular() || info.Size() != int64(len(want)) {
			return fs.ErrInvalid
		}
		data, err := root.ReadFile(path)
		if err != nil || string(data) != want {
			return fs.ErrInvalid
		}
		return nil
	})
	return err == nil && seen == len(entries)
}
