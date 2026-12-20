package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

const verifyNeedsContent = "verify requires --include-content: check commands, their output and edited file paths are transcript content, which AgentView omits by default. Without them no check or edit can be recognized, so no report is produced."

// runVerify prints "Checks after last edit" for one Claude or Codex file.
func runVerify(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	flags.SetOutput(errOut)
	agent := flags.String("agent", "", "claude or codex (required)")
	path := flags.String("file", "", "explicit regular source file (required)")
	content := flags.Bool("include-content", false, "required: read commands, outputs and edited paths")
	asJSON := flags.Bool("json", false, "print the versioned JSON report")
	scope := flags.String("scope", "local", "session identity namespace for this host/account/source environment")
	maxRecord := flags.Int("max-record-bytes", observe.DefaultMaxRecordBytes, "maximum complete JSONL record size")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "unexpected positional arguments")
		return 2
	}
	if *agent != "claude" && *agent != "codex" {
		fmt.Fprintln(errOut, "verify supports --agent claude or codex")
		return 2
	}
	if *path == "" {
		fmt.Fprintln(errOut, "verify requires --file")
		return 2
	}
	if !*content {
		fmt.Fprintln(errOut, verifyNeedsContent)
		return 2
	}
	if *maxRecord < 1 || *maxRecord > observe.MaxRecordBytes {
		fmt.Fprintf(errOut, "max record bytes must be between 1 and %d\n", observe.MaxRecordBytes)
		return 2
	}
	events, err := verify.ReadSource(ctx, *agent, *path, *maxRecord, *scope)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		fmt.Fprintf(errOut, "cannot read source: %q\n", err.Error())
		return 1
	}
	abs, err := filepath.Abs(*path)
	if err != nil {
		abs = *path
	}
	report := verify.Analyze(events).WithSource(abs, *agent)
	if *asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(report)
	} else {
		err = verify.WriteText(out, report)
	}
	if err != nil {
		fmt.Fprintln(errOut, "cannot write output")
		return 1
	}
	return 0
}
