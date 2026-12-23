package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/shbhmrzd/agentview/internal/audit"
	"github.com/shbhmrzd/agentview/internal/evidence"
	"github.com/shbhmrzd/agentview/internal/githubproof"
)

const auditUsage = "agentview audit --file <session.jsonl> --policy <policy.json> [--json]\n       agentview audit --inventory --file <session.jsonl> --agent <claude|codex> --session <id>\n       agentview audit --reconstruct --file <session.jsonl> --agent <claude|codex> --session <id> [--related <file> ...] [--evidence <file>] [--github-pr OWNER/REPO#NUMBER [--github-auth]] [--include-content] [--json]"

func runAudit(ctx context.Context, args []string, out, errOut io.Writer) int {
	return runAuditWithGitHub(ctx, args, out, errOut, githubproof.Fetch)
}

func runAuditWithGitHub(ctx context.Context, args []string, out, errOut io.Writer, fetch githubFetch) int {
	flags := flag.NewFlagSet("audit", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("file", "", "")
	policy := flags.String("policy", "", "")
	reconstruct := flags.Bool("reconstruct", false, "")
	reveal := flags.Bool("include-content", false, "")
	inventory := flags.Bool("inventory", false, "")
	agent := flags.String("agent", "", "")
	session := flags.String("session", "", "")
	asJSON := flags.Bool("json", false, "")
	var related []string
	flags.Func("related", "related session file (repeatable)", func(path string) error {
		if path == "" || len(related) >= 32 {
			return errors.New("expected 1 to 32 related files")
		}
		related = append(related, path)
		return nil
	})
	var bundle string
	flags.Func("evidence", "optional scope and service evidence", func(path string) error {
		if path == "" || bundle != "" {
			return errors.New("expected one evidence file")
		}
		bundle = path
		return nil
	})
	var target pullTarget
	flags.Func("github-pr", "read a single GitHub.com PR", target.set)
	flags.BoolVar(&target.auth, "github-auth", false, "use AGENTVIEW_GITHUB_TOKEN")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, auditUsage)
		fmt.Fprintln(out, "Reconstruct recorded assignments and permission evidence without a policy. Add --related for each child or descendant file, and optionally --evidence for scoped rules and imported outcomes. Add --include-content to reveal tool names and objective previews. Inventory prints tool names. Use --policy for manual drift and permission review. Only --github-pr performs a GitHub.com lookup. Add --github-auth to use AGENTVIEW_GITHUB_TOKEN. See docs/audit.md.")
		return 0
	}
	explicit := *policy == "" && *agent != "" && *session != ""
	valid := false
	switch {
	case *reconstruct:
		valid = explicit && !*inventory
	case *inventory:
		valid = explicit && !*asJSON && !*reveal
	default:
		valid = *policy != "" && *agent == "" && *session == "" && !*reveal
	}
	if len(related) > 0 && !*reconstruct || bundle != "" && len(related) == 0 {
		valid = false
	}
	if target.repo != "" && !*reconstruct || target.auth && target.repo == "" {
		valid = false
	}
	if err != nil || flags.NArg() != 0 || *path == "" || !valid {
		fmt.Fprintln(errOut, auditUsage)
		return 2
	}
	if len(related) > 0 {
		tree, err := audit.Tree(ctx, *agent, *path, *session, related, bundle, *reveal)
		if err != nil {
			fmt.Fprintln(errOut, "audit:", err)
			return 1
		}
		if err = target.attach(ctx, fetch, &tree); err != nil {
			fmt.Fprintln(errOut, "audit:", err)
			return 1
		}
		if *asJSON {
			err = json.NewEncoder(out).Encode(tree)
		} else {
			_, err = io.WriteString(out, treeSummary(tree, *reveal)+githubSummary(tree.GitHub))
		}
		if err != nil {
			fmt.Fprintln(errOut, "audit: cannot write report")
			return 1
		}
		return 0
	}
	if *reconstruct {
		report, err := audit.Reconstruct(ctx, *agent, *path, *session, *reveal)
		if err != nil {
			fmt.Fprintln(errOut, "audit:", err)
			return 1
		}
		if err = target.attach(ctx, fetch, &report); err != nil {
			fmt.Fprintln(errOut, "audit:", err)
			return 1
		}
		if *asJSON {
			err = json.NewEncoder(out).Encode(report)
		} else {
			_, err = io.WriteString(out, reconstructionSummary(report, *reveal)+githubSummary(report.GitHub))
		}
		if err != nil {
			fmt.Fprintln(errOut, "audit: cannot write report")
			return 1
		}
		return 0
	}
	if *inventory {
		src, err := audit.ReadSession(ctx, *agent, *path, *session)
		if err != nil {
			fmt.Fprintln(errOut, "audit:", err)
			return 1
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d normalized events · %d gaps · full range [1, %d)\n", src.Positions, src.Gaps, src.Positions+1)
		for _, e := range src.Events {
			switch {
			case e.Tool == "":
				fmt.Fprintf(&b, "%d gap\n", e.Position)
			case e.Check != "":
				fmt.Fprintf(&b, "%d result for #%d %s\n", e.Position, src.Origin[e.Position], e.Check)
			default:
				fmt.Fprintf(&b, "%d request %+q\n", e.Position, e.Tool)
			}
		}
		_, err = io.WriteString(out, b.String())
		if err != nil {
			return 1
		}
		return 0
	}
	p, err := audit.LoadPolicy(*policy)
	if err != nil {
		fmt.Fprintln(errOut, "audit:", err)
		return 2
	}
	r, err := audit.Review(ctx, p, *path)
	if err != nil {
		fmt.Fprintln(errOut, "audit:", err)
		return 1
	}
	if *asJSON {
		err = json.NewEncoder(out).Encode(r)
	} else {
		_, err = io.WriteString(out, auditSummary(r))
	}
	if err != nil {
		fmt.Fprintln(errOut, "audit: cannot write report")
		return 1
	}
	return 0
}

func auditSummary(r audit.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task [%d, %d) · %d requests · %d unclassified · %d gaps\n", r.From, r.Until, len(r.Requests), r.Unclassified, len(r.Gaps))
	if len(r.Requests) == 0 {
		fmt.Fprintln(&b, "No tool requests observed. Check the task range with --inventory.")
	}
	if len(r.Gaps) > 0 {
		fmt.Fprintf(&b, "Incomplete evidence from event #%d. Gaps break the sequence.\n", r.Gaps[0])
	}
	fmt.Fprintf(&b, "Latest required tool check: %s", r.Check)
	if r.CheckRequest != 0 {
		fmt.Fprintf(&b, " · request #%d", r.CheckRequest)
	}
	if r.CheckResult != 0 {
		fmt.Fprintf(&b, " · result #%d", r.CheckResult)
	}
	fmt.Fprintf(&b, "\nPossible goal drift: %d\n", len(r.Drift))
	const limit = 10
	for _, d := range r.Drift[:min(limit, len(r.Drift))] {
		fmt.Fprintf(&b, "  #%d–#%d · %d secondary requests · check %s", d.Start, d.End, d.Count, d.Check)
		if d.ReturnedAt > 0 {
			fmt.Fprintf(&b, " · primary request #%d\n", d.ReturnedAt)
		} else {
			fmt.Fprintln(&b, " · return unconfirmed")
		}
	}
	fmt.Fprintf(&b, "Authority: %d conflicts · %d need confirmation · %d unknown · %d covered\n", r.Counts[evidence.AuthorityConflict], r.Counts[evidence.AuthorityNeedsConfirmation], r.Counts[evidence.AuthorityUnknown], r.Counts[evidence.AuthorityCovered])
	shown := 0
	for _, a := range r.Requests {
		if a.Status == evidence.AuthorityConflict || a.Environment == "deny" || a.Environment == "conflict" {
			if shown < limit {
				fmt.Fprintf(&b, "  #%d · %s · user %s · policy %s · environment %s\n", a.Position, a.Status, a.User, a.Policy, a.Environment)
			}
			shown++
		}
	}
	if shown > limit || len(r.Drift) > limit {
		fmt.Fprintln(&b, "Showing the first 10 per group. Use --json for all findings.")
	}
	fmt.Fprintln(&b, "Review requests against your task and rules. These signals establish neither intent nor execution. Use --inventory to locate tools and --json for each decision.")
	return b.String()
}
