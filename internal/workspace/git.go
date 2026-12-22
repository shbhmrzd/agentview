package workspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const (
	gitProcessTimeout = 3 * time.Second
	gitWaitDelay      = 150 * time.Millisecond
	gitStdoutLimit    = 1 << 20
	gitStatusLimit    = 4 << 20
	gitStderrLimit    = 16 << 10
)

var (
	errGitUnavailable = errors.New("Git executable unavailable")
	errGitUnsupported = errors.New("Git feature unsupported")
	errGitFailed      = errors.New("Git operation failed")
	errGitMiss        = errors.New("Git returned no match")
	errGitWarning     = errors.New("Git emitted a warning")
	errOutputLimit    = errors.New("Git output limit exceeded")
	errFilterConfig   = errors.New("Git clean or process filter configured")
)

type gitClient interface {
	run(ctx context.Context, dir string, args ...string) ([]byte, error)
}

type gitProcess struct {
	path string
	env  []string
}

func newGit() (gitClient, error) {
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		return nil, errGitUnavailable
	}

	// Preserve Git's ordinary config discovery. Snapshot the allowlisted
	// environment so filter preflight and status use the same values.
	env := []string{
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=",
		"GIT_NO_REPLACE_OBJECTS=1",
	}
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "PATH"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return gitProcess{path: path, env: env}, nil
}

func (git gitProcess) run(parent context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, gitProcessTimeout)
	defer cancel()

	argv := []string{
		"--no-pager", "--no-optional-locks", "--no-lazy-fetch",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.untrackedCache=false",
	}
	cmd := exec.CommandContext(ctx, git.path, append(argv, args...)...)
	cmd.Dir = dir
	cmd.Env = git.env
	cmd.WaitDelay = gitWaitDelay
	if !configureGitProcessGroup(cmd) {
		return nil, errGitUnsupported
	}

	stdout, stdoutWrite, err := os.Pipe()
	if err != nil {
		return nil, errGitFailed
	}
	defer stdout.Close()
	defer stdoutWrite.Close()
	stderr, stderrWrite, err := os.Pipe()
	if err != nil {
		return nil, errGitFailed
	}
	defer stderr.Close()
	defer stderrWrite.Close()

	cmd.Stdout, cmd.Stderr = stdoutWrite, stderrWrite
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errGitFailed
	}
	// The child owns the remaining write ends. Read both streams before
	// reaping so a lingering descendant cannot turn exit 1 into a silent miss.
	stdoutWrite.Close()
	stderrWrite.Close()

	stdoutLimit := int64(gitStdoutLimit)
	if len(args) > 0 && args[0] == "status" {
		stdoutLimit = gitStatusLimit
	}

	closed := make(chan struct{})
	stopClosing := context.AfterFunc(ctx, func() {
		_ = cmd.Cancel()
		_ = stdout.Close()
		_ = stderr.Close()
		close(closed)
	})
	var output, diagnostic []byte
	var stdoutErr, stderrErr error
	var readers sync.WaitGroup
	readers.Go(func() {
		output, stdoutErr = readGitOutput(stdout, stdoutLimit)
		if stdoutErr != nil {
			cancel()
		}
	})
	readers.Go(func() {
		diagnostic, stderrErr = readGitOutput(stderr, gitStderrLimit)
		if stderrErr != nil {
			cancel()
		}
	})
	readers.Wait()
	if !stopClosing() {
		<-closed
	}
	waitErr := cmd.Wait()

	switch {
	case parent.Err() != nil:
		return nil, parent.Err()
	case errors.Is(stdoutErr, errOutputLimit), errors.Is(stderrErr, errOutputLimit):
		return nil, errOutputLimit
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, context.DeadlineExceeded
	case stdoutErr != nil || stderrErr != nil:
		return nil, errGitFailed
	case waitErr != nil:
		return nil, classifyGitExit(waitErr, output, diagnostic)
	case len(diagnostic) != 0:
		return nil, errGitWarning
	default:
		return output, nil
	}
}

func readGitOutput(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if int64(len(data)) > limit {
		return nil, errOutputLimit
	}
	return data, err
}

func classifyGitExit(err error, stdout, stderr []byte) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == 1 && len(stdout) == 0 && len(stderr) == 0 {
			return errGitMiss
		}
		if exit.ExitCode() == 129 && (bytes.HasPrefix(stderr, []byte("unknown option:")) ||
			bytes.HasPrefix(stderr, []byte("error: unknown option")) ||
			bytes.HasPrefix(stderr, []byte("error: unknown switch"))) {
			return errGitUnsupported
		}
	}
	return errGitFailed
}

func checkFilters(ctx context.Context, git gitClient, dir string) error {
	_, err := git.run(ctx, dir, "config", "--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|process)$`)
	switch {
	case errors.Is(err, errGitMiss):
		return nil
	case err == nil:
		return errFilterConfig
	default:
		return err
	}
}
