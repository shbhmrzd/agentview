package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/shbhmrzd/agentview/internal/handoff"
	"github.com/shbhmrzd/agentview/internal/workspace"
)

const resumeUsage = "agentview resume [--repo DIR] [--agent claude|codex --session ID [--include-content]] [--json] [--help]"

const resumeHelp = `Usage: ` + resumeUsage + `

Create a portable handoff from a fresh local Git worktree scan.
  --repo DIR         Start in DIR (default: current directory)
  --agent PROVIDER   Select a Claude or Codex session together with --session
  --session ID       Select an exact session ID
  --include-content  Read selected session content for recorded checks
  --json             Print a versioned handoff as JSON (default: text)
  --help             Show this help

Git is the only source by default. An explicit selection can use session
metadata. Use --include-content to include recorded checks. Use status --paths
for checkout navigation. Run resume again to refresh the observation.
`

type resumeOptions struct {
	dir, agent, session        string
	includeContent, json, help bool
}

func parseResumeOptions(args []string) (resumeOptions, error) {
	var opts resumeOptions
	seen := make(map[string]bool)
	invalid := errors.New("resume usage: invalid options (see agentview resume --help)")
	for len(args) > 0 {
		name, value, assigned := strings.Cut(args[0], "=")
		args = args[1:]
		if seen[name] {
			return opts, invalid
		}
		seen[name] = true
		switch name {
		case "--repo", "--agent", "--session":
			if !assigned {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") {
					return opts, invalid
				}
				value, args = args[0], args[1:]
			}
			if value == "" || strings.ContainsRune(value, 0) {
				return opts, invalid
			}
			switch name {
			case "--repo":
				opts.dir = value
			case "--agent":
				opts.agent = value
			case "--session":
				opts.session = value
			}
		case "--include-content", "--json", "--help":
			if assigned {
				return opts, invalid
			}
			switch name {
			case "--include-content":
				opts.includeContent = true
			case "--json":
				opts.json = true
			case "--help":
				opts.help = true
			}
		default:
			return opts, invalid
		}
	}
	if !opts.help && ((opts.agent == "") != (opts.session == "") || opts.includeContent && opts.agent == "") {
		return opts, errors.New("resume usage: --agent and --session must be used together and are required for --include-content")
	}
	return opts, nil
}

type resumeSource func(ctx context.Context, provider, id, root, checkout, head string, includeContent bool) handoff.Evidence

func runResume(ctx context.Context, args []string, out, errOut io.Writer) int {
	return runResumeWithSource(ctx, args, out, errOut, handoff.Select)
}

func runResumeWithSource(ctx context.Context, args []string, out, errOut io.Writer, selectSource resumeSource) int {
	opts, err := parseResumeOptions(args)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	var output bytes.Buffer
	if opts.help {
		output.WriteString(resumeHelp)
	} else {
		scanOpts := workspace.Options{Dir: opts.dir}
		var report workspace.Report
		var identity *workspace.CurrentIdentity
		if resumeProvider(opts.agent) {
			report, identity, err = workspace.ScanCurrent(ctx, scanOpts)
		} else {
			report, err = workspace.Scan(ctx, scanOpts)
		}
		if err != nil {
			fmt.Fprintln(errOut, "cannot observe the selected Git worktree")
			return 1
		}
		evidence := resumeEvidence(ctx, opts, identity, selectSource)
		if ctx.Err() != nil {
			fmt.Fprintln(errOut, "resume canceled")
			return 1
		}
		brief, err := handoff.Build(report, evidence)
		if err != nil {
			fmt.Fprintln(errOut, "cannot build a handoff for the selected Git worktree")
			return 1
		}
		if opts.json {
			if err := json.NewEncoder(&output).Encode(brief); err != nil {
				fmt.Fprintln(errOut, "resume brief write failed")
				return 1
			}
		} else {
			output.WriteString(brief.Text())
		}
	}
	if n, err := out.Write(output.Bytes()); err != nil || n != output.Len() {
		fmt.Fprintln(errOut, "resume brief write failed")
		return 1
	}
	return 0
}

func resumeProvider(agent string) bool {
	return agent == "claude" || agent == "codex"
}

func resumeEvidence(ctx context.Context, opts resumeOptions, identity *workspace.CurrentIdentity, selectSource resumeSource) handoff.Evidence {
	switch {
	case opts.agent == "":
		return handoff.Evidence{}
	case !resumeProvider(opts.agent):
		return resumeGap("", "unsupported_provider")
	case identity == nil:
		return resumeGap(opts.agent, "checkout_unavailable")
	case !identity.Unchanged(ctx):
		return resumeGap(opts.agent, "checkout_changed")
	}
	var root string
	if home, err := os.UserHomeDir(); err == nil {
		root = serveRoots(home, opts.agent, "", false, false)[0].Path
	}
	evidence := selectSource(ctx, opts.agent, opts.session, root, identity.Root(), identity.OID(), opts.includeContent)
	if !identity.Unchanged(ctx) {
		return resumeGap(opts.agent, "checkout_changed")
	}
	return evidence
}

func resumeGap(provider, gap string) handoff.Evidence {
	return handoff.Evidence{Selection: "unavailable", Provider: provider, Gap: gap}
}
