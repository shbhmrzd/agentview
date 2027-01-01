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

// runVerify keeps the detailed file report separate from the redacted group view.
func runVerify(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	flags.SetOutput(errOut)
	agent := flags.String("agent", "", "claude or codex (both by default in workspace mode)")
	path := flags.String("file", "", "explicit source instead of workspace discovery")
	dir := flags.String("dir", "", "session root for one provider")
	current := flags.Bool("current", false, "summarize the current provider session (requires --agent and --include-content)")
	session := flags.String("session", "", "exact session ID in the selected provider roots")
	content := flags.Bool("include-content", false, "required: read commands, outputs and edited paths")
	asJSON := flags.Bool("json", false, "print the versioned JSON report")
	scope := flags.String("scope", "local", "session identity namespace for this host/account/source environment")
	maxRecord := flags.Int("max-record-bytes", observe.DefaultMaxRecordBytes, "maximum complete JSONL record size")
	summary := flags.Bool("summary", false, "omit private paths, arguments and messages")
	large := flags.Bool("large-summary", false, "read long sessions in batches for a redacted summary (requires --include-content)")
	var related []string
	flags.Func("related", "[claude:|codex:]path to a related source (repeatable, implies --summary)", func(s string) error { related = append(related, s); return nil })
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
	if *agent != "" && *agent != "claude" && *agent != "codex" {
		fmt.Fprintln(errOut, "verify supports --agent claude or codex")
		return 2
	}
	if *maxRecord < 1 || *maxRecord > observe.MaxRecordBytes {
		fmt.Fprintf(errOut, "max record bytes must be between 1 and %d\n", observe.MaxRecordBytes)
		return 2
	}
	if *large && !*content {
		fmt.Fprintln(errOut, verifyNeedsContent)
		return 2
	}
	selection := verifySelection{agent: *agent, id: *session, dir: *dir, related: related, content: *content, asJSON: *asJSON, maxRecord: *maxRecord, scope: *scope, large: *large}
	if *current {
		return selection.current(ctx, flags, out, errOut)
	}
	if *path == "" {
		return selection.discover(ctx, out, errOut)
	}
	if *agent == "" || *session != "" || *dir != "" {
		fmt.Fprintln(errOut, "--file requires --agent and cannot be combined with --dir or --session")
		return 2
	}
	if !*content {
		fmt.Fprintln(errOut, verifyNeedsContent)
		return 2
	}
	if *large || *summary || len(related) > 0 {
		extra, err := relatedFiles(*agent, related)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
		files := append([]verifyFile{{*agent, *path}}, extra...)
		sources, err := readSummaryGroup(ctx, files, *maxRecord, *scope, *large)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		report := summarizeVerification(files, sources)
		if *large {
			if err := validateLargeSummary(ctx, report); err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}
		}
		if err := writeVerifySummary(out, report, *asJSON); err != nil {
			fmt.Fprintln(errOut, "cannot write output")
			return 1
		}
		return 0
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
