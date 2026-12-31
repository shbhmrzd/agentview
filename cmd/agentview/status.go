package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/workspace"
)

const statusUsage = "agentview status [--repo DIR] [--base REF] [--all] [--paths] [--fingerprint] [--json] [--help]"

const statusHelp = `Usage: ` + statusUsage + `

Show Git changes and local commit distances across a repository's worktrees.
  --repo DIR   Start in DIR (default: current directory)
  --base REF   Use a full local branch or remote-tracking ref (refs/heads/...
               or refs/remotes/...). Default: local origin/HEAD target,
               origin/main, then main.
  --all        Show every checkout in text (default: current plus up to four
               siblings with actions)
  --paths      Include absolute checkout paths
  --fingerprint  Read tracked and non-ignored untracked files in the current
                 checkout twice. Print a private input key or fail if incomplete.
  --json       Print one versioned JSON report with every checkout
  --help       Show this help

Text is the default even when redirected. Ahead and behind count commits on
each side of the selected local base. Status does not fetch or inspect agent
sessions. Git ignore rules apply, and nested submodule edits are omitted.
Configured clean or process filters cause status to skip a checkout's file
changes. Partial coverage means some observations were unavailable.
`

type statusOptions struct {
	workspace.Options
	all, json, help bool
}

func parseStatusOptions(args []string) (statusOptions, error) {
	var opts statusOptions
	seen := make(map[string]bool)
	invalid := errors.New("status usage: invalid options; use agentview status --help")
	for len(args) > 0 {
		name, value, assigned := strings.Cut(args[0], "=")
		args = args[1:]
		if seen[name] {
			return opts, invalid
		}
		seen[name] = true
		switch name {
		case "--repo", "--base":
			if !assigned {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") {
					return opts, invalid
				}
				value, args = args[0], args[1:]
			}
			if value == "" || strings.ContainsRune(value, 0) {
				return opts, invalid
			}
			if name == "--repo" {
				opts.Dir = value
			} else {
				opts.Base = value
			}
		case "--all", "--paths", "--fingerprint", "--json", "--help":
			if assigned {
				return opts, invalid
			}
			switch name {
			case "--all":
				opts.all = true
			case "--paths":
				opts.IncludePaths = true
			case "--fingerprint":
				opts.Fingerprint = true
			case "--json":
				opts.json = true
			case "--help":
				opts.help = true
			}
		default:
			return opts, invalid
		}
	}
	return opts, nil
}

func runStatus(ctx context.Context, args []string, out, errOut io.Writer) int {
	return runStatusWithScan(ctx, args, out, errOut, workspace.Scan)
}

func runStatusWithScan(ctx context.Context, args []string, out, errOut io.Writer, scan func(context.Context, workspace.Options) (workspace.Report, error)) int {
	opts, err := parseStatusOptions(args)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	var output bytes.Buffer
	if opts.help {
		output.WriteString(statusHelp)
	} else {
		report, err := scan(ctx, opts.Options)
		switch {
		case ctx.Err() != nil || errors.Is(err, context.Canceled):
			fmt.Fprintln(errOut, "status scan canceled")
			return 1
		case errors.Is(err, workspace.ErrInvalidBase):
			fmt.Fprintln(errOut, "status usage: --base must name an existing local branch or remote-tracking ref")
			return 2
		case err != nil:
			// Scan's public errors contain fixed text only.
			fmt.Fprintln(errOut, err)
			return 1
		}
		if opts.json {
			if err := json.NewEncoder(&output).Encode(report); err != nil {
				fmt.Fprintln(errOut, "status report write failed")
				return 1
			}
		} else {
			renderStatusText(&output, report, opts.all)
		}
	}
	if n, err := out.Write(output.Bytes()); err != nil || n != output.Len() {
		fmt.Fprintln(errOut, "status report write failed")
		return 1
	}
	return 0
}

func renderStatusText(out *bytes.Buffer, report workspace.Report, all bool) {
	base := "unavailable"
	if report.Base.Ref != nil && report.Base.OID != nil {
		base = statusLabel(*report.Base.Ref) + " @ " + shortStatusOID(*report.Base.OID)
	}
	fmt.Fprintf(out, "%s · local base %s · %s\n", statusCount(report.Total, "worktree", "worktrees"), base, report.Coverage)
	if report.InputFingerprint != "" {
		fmt.Fprintf(out, "Current checkout input fingerprint: %s\n", report.InputFingerprint)
	}
	gaps := make(map[string]int)
	var shown, hiddenActionable, hiddenQuiet, known int
	for _, row := range report.Worktrees {
		for _, gap := range row.Gaps {
			gaps[gap]++
		}
		if row.State != "unknown" {
			known++
		}
		switch {
		case all || row.Current:
			renderStatusRow(out, row)
		case row.Action == "none":
			hiddenQuiet++
		case shown < 4:
			renderStatusRow(out, row)
			shown++
		default:
			hiddenActionable++
		}
	}
	if hiddenActionable+hiddenQuiet > 0 {
		var hidden []string
		if hiddenActionable > 0 {
			hidden = append(hidden, statusCount(hiddenActionable, "actionable checkout", "actionable checkouts"))
		}
		if hiddenQuiet > 0 {
			hidden = append(hidden, statusCount(hiddenQuiet, "quiet checkout", "quiet checkouts"))
		}
		fmt.Fprintf(out, "%s hidden · --all to inspect\n", strings.Join(hidden, " · "))
	}
	if len(gaps) > 0 {
		names := make([]string, 0, len(gaps))
		for gap := range gaps {
			names = append(names, gap)
		}
		sort.Strings(names)
		var counts []string
		for _, name := range names {
			counts = append(counts, fmt.Sprintf("%s (%d)", name, gaps[name]))
		}
		fmt.Fprintf(out, "Gaps  %s\n", strings.Join(counts, " · "))
	}
	fmt.Fprintln(out, "Next  "+statusAdvice(report, gaps, known))
}

func renderStatusRow(out *bytes.Buffer, row workspace.Worktree) {
	prefix := "    "
	if row.Current {
		prefix = "Here"
	}
	head := "unknown HEAD"
	switch {
	case row.Branch != nil:
		head = statusLabel(*row.Branch)
		if row.Head == "unborn" {
			head += " (unborn)"
		}
	case row.Head == "detached" && row.OID != nil:
		head = "detached @ " + shortStatusOID(*row.OID)
	case row.Head == "branch" || row.Head == "unborn":
		head = row.Head + " (label unavailable)"
	}
	fmt.Fprintf(out, "%s  %s  %s  ", prefix, row.Key, head)
	var details []string
	switch row.State {
	case "clean":
		details = append(details, "clean")
	case "unknown":
		details = append(details, "unknown changes")
	}
	if c := row.Changes; c != nil {
		for _, count := range []struct {
			value            int
			singular, plural string
		}{
			{c.Staged, "staged", "staged"},
			{c.Unstaged, "unstaged", "unstaged"},
			{c.UntrackedEntries, "untracked entry", "untracked entries"},
			{c.Conflicts, "conflict", "conflicts"},
		} {
			if count.value > 0 {
				details = append(details, statusCount(count.value, count.singular, count.plural))
			}
		}
	}
	if row.Ahead == nil || row.Behind == nil {
		details = append(details, "commit comparison unavailable")
	} else if *row.Ahead != 0 || *row.Behind != 0 {
		details = append(details, fmt.Sprintf("%d ahead", *row.Ahead), fmt.Sprintf("%d behind", *row.Behind))
	}
	if row.Locked {
		details = append(details, "locked")
	}
	if row.Prunable {
		details = append(details, "prunable")
	}
	if row.Path != nil {
		details = append(details, strconv.QuoteToASCII(*row.Path))
	}
	fmt.Fprintln(out, strings.Join(details, " · "))
}

func statusAdvice(report workspace.Report, gaps map[string]int, known int) string {
	next := report.Next()
	if next != nil {
		switch next.Action {
		case "resolve_conflicts":
			return fmt.Sprintf("Inspect unresolved index entries in %s.", next.Key)
		case "inspect_checkout":
			if known == 0 {
				return fmt.Sprintf("No checkout could be checked. Inspect the listed gaps manually, starting with %s.", next.Key)
			}
			return fmt.Sprintf("Inspect checkout %s manually (%s).", next.Key, strings.Join(next.Gaps, ", "))
		case "review_changes":
			return fmt.Sprintf("Review the changes in %s before handing off.", next.Key)
		case "compare_commits":
			return fmt.Sprintf("Compare the extra local commits in %s with the selected base.", next.Key)
		}
	}
	switch {
	case report.Coverage == "complete":
		return "No local changes or extra commits observed in the checked worktrees."
	case len(gaps) == 1 && gaps["missing_base"] > 0:
		return "No file changes observed. Commit comparison unavailable. Supply a local --base ref."
	case gaps["missing_base"] > 0:
		return "Supply a local --base ref and inspect the listed gaps before relying on commit distances."
	case gaps["shallow"] > 0:
		return "Inspect the shallow history before relying on commit distances."
	case gaps["unrelated"] > 0 || gaps["comparison_failed"] > 0 || gaps["unborn"] > 0:
		return "Inspect the listed branch history or supply a usable local --base ref before relying on commit distances."
	default:
		return "Inspect the listed gaps before relying on the report."
	}
}

func shortStatusOID(oid string) string {
	return oid[:min(8, len(oid))]
}

func statusLabel(label string) string {
	quoted := strconv.QuoteToASCII(label)
	if quoted[1:len(quoted)-1] == label && !strings.ContainsRune(label, ' ') {
		return label
	}
	return quoted
}

func statusCount(count int, singular, plural string) string {
	if count == 1 {
		return "1 " + singular
	}
	return strconv.Itoa(count) + " " + plural
}
