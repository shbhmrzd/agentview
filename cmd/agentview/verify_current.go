package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/shbhmrzd/agentview/internal/verify"
)

// Keep the native ID out of both command arguments and diagnostics. In
// particular an empty ID must never become discovery's "any parent" query.
var currentSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$`)

func (s verifySelection) current(ctx context.Context, flags *flag.FlagSet, out, errOut io.Writer) int {
	var variable string
	switch s.agent {
	case "codex":
		variable = "CODEX_THREAD_ID"
	case "claude":
		variable = "CLAUDE_CODE_SESSION_ID"
	default:
		fmt.Fprintln(errOut, "--current requires --agent codex or --agent claude")
		return 2
	}
	if !s.content {
		fmt.Fprintln(errOut, verifyNeedsContent)
		return 2
	}
	// Reject selector flags even when they explicitly supply an empty string.
	var conflict bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "file", "dir", "session", "related":
			conflict = true
		}
	})
	if conflict {
		fmt.Fprintln(errOut, "--current cannot be combined with --session, --file, --dir or --related")
		return 2
	}
	s.id = os.Getenv(variable)
	if !currentSessionID.MatchString(s.id) {
		fmt.Fprintf(errOut, "--current requires a valid %s from the selected provider\n", variable)
		return 2
	}
	// Ordinary discovery errors may include paths. Emit only fixed diagnostics
	// when the response is intended for a coding agent.
	code, err := s.runDiscovery(ctx, out)
	// Only print the matching constant, never the underlying error or its context.
	for _, limit := range []error{errSourceSize, errSourceEvents, errGroupSize, errGroupEvents, errGroupCount,
		errLargeSource, errLargeGroup, errGroupContent, errLargeIncomplete, verify.ErrSummaryContent} {
		if errors.Is(err, limit) {
			fmt.Fprintf(errOut, "%s. No verification report was produced. Review the checks manually.\n", limit)
			return code
		}
	}
	switch code {
	case 1:
		fmt.Fprintln(errOut, "could not read or report the current session. Check local access and snapshot limits.")
	case 2:
		fmt.Fprintln(errOut, "could not select a unique current session and its workers. Check the provider and original working directory.")
	}
	return code
}
