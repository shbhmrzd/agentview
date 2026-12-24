package policy

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Inventory limits keep scans of untrusted repositories predictable.
const (
	maxEntries    = 100_000
	maxDepth      = 32
	maxFiles      = 512
	maxFileBytes  = 1 << 20
	maxTotalBytes = 16 << 20
	readDirBatch  = 128
)

var errLimit = errors.New("policy inventory limit exceeded")

// FileKind classifies repository files that commonly define workflows,
// builds, or tests. Paths use portable slash separators.
func FileKind(name string) string {
	p := strings.TrimPrefix(path.Clean(strings.ReplaceAll(name, "\\", "/")), "./")
	base := path.Base(p)
	if strings.HasPrefix(p, ".github/workflows/") && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")) {
		return "workflow"
	}
	switch p {
	case ".circleci/config.yml", ".circleci/config.yaml", ".gitlab-ci.yml", "Jenkinsfile", "azure-pipelines.yml", "azure-pipelines.yaml", "bitbucket-pipelines.yml", "bitbucket-pipelines.yaml", ".buildkite/pipeline.yml", ".buildkite/pipeline.yaml", "appveyor.yml":
		return "workflow"
	}
	switch base {
	case "Makefile", "GNUmakefile", "go.mod", "pom.xml", "build.gradle", "build.gradle.kts", "package.json", "Cargo.toml", "CMakeLists.txt", "meson.build", "Justfile", "Taskfile.yml", "Taskfile.yaml", "mix.exs", "Gemfile", "composer.json", "requirements.txt", "Pipfile", "Dockerfile", "WORKSPACE", "BUILD.bazel", "bazel.build":
		return "build"
	}
	switch base {
	case "pytest.ini", ".coveragerc", "tox.ini", "setup.cfg", "pyproject.toml", "jest.config.js", "jest.config.cjs", "jest.config.mjs", "jest.config.ts", "jest.config.json", "vitest.config.js", "vitest.config.ts", "playwright.config.js", "playwright.config.ts", "cypress.config.js", "cypress.config.ts", "karma.conf.js", "phpunit.xml", "phpunit.xml.dist", "pytest.toml", "rust-toolchain.toml":
		return "test"
	}
	return ""
}

// Scan reads recognized policy files under dir and any explicitly requested
// extra paths. Extra paths use portable slash syntax and may be absent.
func Scan(dir string, extra []string) (map[string][]byte, error) {
	info, err := os.Lstat(filepath.Clean(dir))
	if err != nil || !info.IsDir() {
		return nil, errors.New("expected a policy directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open policy root: %w", err)
	}
	defer root.Close()

	requested := make(map[string]struct{}, len(extra))
	for _, p := range extra {
		clean, err := validExtra(p)
		if err != nil {
			return nil, err
		}
		requested[clean] = struct{}{}
	}
	out := make(map[string][]byte)
	entries, files, total := 0, 0, 0
	var walk func(string, int) error
	walk = func(rel string, depth int) error {
		if depth > maxDepth {
			return errLimit
		}
		f, err := root.Open(rel)
		if err != nil {
			return fmt.Errorf("read policy inventory: %w", err)
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return fmt.Errorf("read policy inventory: %w", err)
		}
		if !st.IsDir() {
			return nil
		}
		for {
			batch, e := f.ReadDir(readDirBatch)
			for _, ent := range batch {
				entries++
				if entries > maxEntries {
					return errLimit
				}
				name := ent.Name()
				if !utf8.ValidString(name) {
					return fmt.Errorf("invalid policy path")
				}
				child := name
				if rel != "." {
					child = rel + "/" + name
				}
				info, ie := ent.Info()
				if ie != nil {
					return fmt.Errorf("inspect policy path: %w", ie)
				}
				if info.Mode()&os.ModeSymlink != 0 {
					if FileKind(child) != "" || isPolicyDir(child) {
						return fmt.Errorf("policy path is a symlink")
					}
					if _, ok := requested[child]; ok {
						return fmt.Errorf("requested policy path is a symlink: %s", child)
					}
					continue
				}
				if info.IsDir() {
					if FileKind(child) != "" {
						return fmt.Errorf("policy path is a directory")
					}
					if _, ok := requested[child]; ok {
						return fmt.Errorf("requested policy path is a directory: %s", child)
					}
					if isIgnoredDir(child) {
						continue
					}
					if err := walk(child, depth+1); err != nil {
						return err
					}
					continue
				}
				if !info.Mode().IsRegular() {
					if FileKind(child) != "" {
						return fmt.Errorf("policy path is not a regular file")
					}
					if _, ok := requested[child]; ok {
						return fmt.Errorf("requested policy path is not a regular file")
					}
					continue
				}
				if FileKind(child) == "" {
					if _, ok := requested[child]; !ok {
						continue
					}
				}
				data, err := readRegular(root, child, maxFileBytes)
				if err != nil {
					return err
				}
				files++
				total += len(data)
				if files > maxFiles || total > maxTotalBytes {
					return errLimit
				}
				out[child] = data
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return fmt.Errorf("read policy inventory: %w", e)
			}
		}
		return nil
	}
	if err := walk(".", 0); err != nil {
		return nil, err
	}
	for p := range requested {
		if _, ok := out[p]; ok {
			continue
		}
		present, err := checkExtra(root, p)
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		data, err := readRegular(root, p, maxFileBytes)
		if err != nil {
			return nil, err
		}
		files++
		total += len(data)
		if files > maxFiles || total > maxTotalBytes {
			return nil, errLimit
		}
		out[p] = data
	}
	return out, nil
}

func checkExtra(root *os.Root, name string) (bool, error) {
	parts := strings.Split(name, "/")
	current := ""
	for i, part := range parts {
		if part == ".git" || part == "node_modules" || part == "vendor" {
			return false, fmt.Errorf("requested policy path is in an ignored directory")
		}
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
		info, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("inspect requested policy path")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("requested policy path is a symlink: %s", name)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return false, nil
		}
		if i == len(parts)-1 && info.IsDir() {
			return false, fmt.Errorf("requested policy path is a directory: %s", name)
		}
	}
	return true, nil
}

func validExtra(p string) (string, error) {
	if p == "" || isIgnoredDir(p) || strings.Count(p, "/") > maxDepth || !utf8.ValidString(p) || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || filepath.IsAbs(p) || strings.Contains(p, ":") {
		return "", fmt.Errorf("invalid extra policy path")
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != p {
		return "", fmt.Errorf("invalid extra policy path")
	}
	return clean, nil
}

func isIgnoredDir(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == ".git" || part == "node_modules" || part == "vendor" {
			return true
		}
	}
	return false
}

func isPolicyDir(p string) bool {
	return p == ".github" || p == ".github/workflows" || p == ".circleci" || p == ".buildkite"
}

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("read policy file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("policy path is a symlink: %s", name)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("policy path is not a regular file: %s", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("read policy file: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(info, st) {
		return nil, fmt.Errorf("policy path is not a regular file")
	}
	beforeSize, beforeMod := st.Size(), st.ModTime()
	if beforeSize > limit {
		return nil, errLimit
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read policy file: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, errLimit
	}
	after, err := root.Lstat(name)
	if err != nil || int64(len(b)) != beforeSize || !os.SameFile(st, after) || after.Size() != beforeSize || !after.ModTime().Equal(beforeMod) {
		return nil, fmt.Errorf("policy file changed while reading")
	}
	return b, nil
}
