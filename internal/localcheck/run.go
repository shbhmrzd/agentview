package localcheck

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	maxOutput = 1 << 20
	maxTime   = 20 * time.Minute
)

type State string

const (
	NotStarted  State = "not_started"
	Exited      State = "exited"
	Interrupted State = "interrupted"
	TimedOut    State = "timed_out"
	OutputLimit State = "output_limit"
	Incomplete  State = "incomplete"
)

// Result intentionally carries no output, command paths or OS diagnostics.
// A normal exit, even code zero, does not establish that any tests ran.
type Result struct {
	State    State
	ExitCode *int
	Summary  Summary
}

// Run only accepts the prepared definition. The caller is responsible for
// approval and for checking checkout inputs before and after this call.
func (p *Plan) Run(parent context.Context) Result {
	ctx, cancel := context.WithTimeout(parent, maxTime)
	defer cancel()
	if ctx.Err() != nil {
		return stopped(ctx.Err())
	}
	if !p.Unchanged() {
		return Result{State: NotStarted}
	}
	cmd := exec.CommandContext(ctx, p.executable, strings.Fields(string(p.scope))[1:]...)
	cmd.Dir, cmd.Env = p.root, p.env
	cmd.WaitDelay = time.Second
	if !supervise(cmd) {
		return Result{State: NotStarted}
	}
	output := capture{cancel: cancel, remaining: maxOutput}
	cmd.Stdout = stream{&output, &output.stdout}
	cmd.Stderr = stream{&output, &output.stderr}
	err := cmd.Run()
	if output.exceeded {
		return Result{State: OutputLimit}
	}
	if ctx.Err() != nil {
		return stopped(ctx.Err())
	}
	if cmd.ProcessState == nil {
		return Result{State: NotStarted}
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// A descendant kept an output pipe open after the leader exited.
		_ = cmd.Cancel()
		return Result{State: Incomplete}
	}
	var exit *exec.ExitError
	if !cmd.ProcessState.Exited() || (err != nil && !errors.As(err, &exit)) {
		return Result{State: Incomplete}
	}
	code := cmd.ProcessState.ExitCode()
	return Result{State: Exited, ExitCode: &code, Summary: summarize(p.scope, output.stdout.String(), output.stderr.String())}
}

func stopped(err error) Result {
	if errors.Is(err, context.DeadlineExceeded) {
		return Result{State: TimedOut}
	}
	return Result{State: Interrupted}
}

// os/exec copies stdout and stderr concurrently. Charge both against one
// budget and discard any excess while the process group is being stopped.
type capture struct {
	mu             sync.Mutex
	cancel         context.CancelFunc
	remaining      int
	exceeded       bool
	stdout, stderr bytes.Buffer
}

type stream struct {
	*capture
	dest *bytes.Buffer
}

func (s stream) Write(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := min(len(data), s.remaining)
	s.dest.Write(data[:n])
	s.remaining -= n
	if n < len(data) && !s.exceeded {
		s.exceeded = true
		s.cancel()
	}
	return len(data), nil
}
