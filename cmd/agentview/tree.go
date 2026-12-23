package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/audit"
)

func location(p audit.Position) string { return fmt.Sprintf("S%d #%d", p.Source, p.Request) }

func treeSummary(r audit.TreeReport, reveal bool) string {
	var b strings.Builder
	total, outside, unknown, declined, gaps := 0, 0, 0, 0, 0
	for _, node := range r.Nodes {
		gaps += len(node.Gaps)
		if node.Source == 0 {
			continue
		}
		for _, c := range node.Calls {
			total++
			switch c.Scope.Status {
			case "outside_scope":
				outside++
			case "unknown":
				unknown++
			}
			if c.Decision.State == "reject" {
				declined++
			}
		}
	}
	fmt.Fprintf(&b, "Delegation review · %d linked agents · %d child requests\n", len(r.Nodes)-1, total)
	fmt.Fprintf(&b, "Outside scope %d · Scope unknown %d · Child rejections %d\n", outside, unknown, declined)
	fmt.Fprintln(&b, "S0 is the parent. S1 onward follow --related order. # identifies an event in that file.")
	if gaps > 0 {
		fmt.Fprintf(&b, "History gaps in linked sources · %d\n", gaps)
	}
	for _, n := range r.Unlinked {
		fmt.Fprintf(&b, "S%d unlinked · actions excluded\n", n)
	}
	const limit = 12
	if len(r.Links) > 0 {
		fmt.Fprintln(&b, "\nDelegations")
	}
	nodes := map[int]audit.TreeNode{}
	for _, n := range r.Nodes {
		nodes[n.Source] = n
	}

	launches := map[audit.Position]audit.TreeCall{}
	for _, n := range r.Nodes {
		for _, c := range n.Calls {
			if c.Kind == "delegation" {
				launches[audit.Position{Source: n.Source, Request: c.Request}] = c
			}
		}
	}
	for _, l := range r.Links[:min(limit, len(r.Links))] {
		p := audit.Position{Source: l.Parent, Request: l.Request}
		fmt.Fprintf(&b, "  %s", location(p))
		if l.Receipt != 0 {
			fmt.Fprintf(&b, " → result #%d", l.Receipt)
		}
		if l.Child == 0 {
			fmt.Fprintf(&b, " · unresolved (%s)\n", strings.ReplaceAll(l.Reason, "_", " "))
			continue
		}
		c := launches[p]
		fmt.Fprintf(&b, " → S%d · launch decision %s\n", l.Child, c.Decision.State)
		if c.PrecedingUser != 0 {
			fmt.Fprintf(&b, "    Preceding user message #%d", c.PrecedingUser)
			if reveal {
				for _, u := range nodes[l.Parent].Instructions {
					if u.Position == c.PrecedingUser {
						fmt.Fprint(&b, preview(u))
						break
					}
				}
			}
			fmt.Fprintln(&b)
		}
		if c.Assignment == nil {
			fmt.Fprintln(&b, "    Assignment unavailable")
		} else if reveal {
			fmt.Fprintf(&b, "    Assignment%s\n", preview(*c.Assignment))
		}
	}
	rootOps := 0
	for _, c := range nodes[0].Calls {
		if c.Operation == "" {
			continue
		}
		if rootOps == 0 {
			fmt.Fprintln(&b, "\nRoot operations · no inherited scope")
		}
		if rootOps < limit {
			fmt.Fprintf(&b, "  S0 #%d · operation %s\n", c.Request, c.Operation)
		}
		rootOps++
	}
	if total > 0 {
		fmt.Fprintln(&b, "\nChild requests")
	}
	shown := 0
	for pass := 0; pass < 2 && shown < limit; pass++ {
		for _, node := range r.Nodes {
			if node.Source == 0 {
				continue
			}
			for _, c := range node.Calls {
				if shown >= limit {
					break
				}
				attention := c.Scope.Status == "outside_scope" || c.Decision.State == "reject" || c.Rejected != nil || c.Blocked != nil || c.Service != "unobserved" || c.Context.Elevation == "requested"
				if attention != (pass == 0) {
					continue
				}
				shown++
				fmt.Fprintf(&b, "  %s", location(audit.Position{Source: node.Source, Request: c.Request}))
				if c.Operation != "" {
					fmt.Fprintf(&b, " · operation %s", c.Operation)
				}
				if c.Tool != "" {
					fmt.Fprint(&b, " ", strconv.Quote(c.Tool))
				}
				fmt.Fprintf(&b, " · %s", strings.ReplaceAll(c.Scope.Status, "_", " "))
				if c.Scope.Boundary != nil {
					fmt.Fprintf(&b, " · %s at %s", strings.ReplaceAll(c.Scope.Reason, "_", " "), location(*c.Scope.Boundary))
				}
				fmt.Fprint(&b, "\n    Via ")
				for i, p := range node.Via {
					if i > 0 {
						fmt.Fprint(&b, " → ")
					}
					fmt.Fprint(&b, location(p))
				}
				fmt.Fprintf(&b, " · decision %s", c.Decision.State)
				if c.Decision.Source != "" {
					fmt.Fprintf(&b, " (%s)", c.Decision.Source)
				}
				if c.Result != 0 {
					fmt.Fprintf(&b, " · result #%d (%s)", c.Result, strings.ReplaceAll(c.Outcome, "_", " "))
				} else {
					fmt.Fprint(&b, " · no result observed")
				}
				fmt.Fprintln(&b)
				if c.Rejected != nil {
					fmt.Fprintf(&b, "    Recorded launch rejection at %s\n", location(*c.Rejected))
				}
				if c.Blocked != nil {
					fmt.Fprintf(&b, "    Launch outside scope at %s\n", location(*c.Blocked))
				}
				if c.Context.Elevation == "requested" {
					fmt.Fprintln(&b, "    Elevated access requested")
				}
				if c.Service != "unobserved" {
					fmt.Fprintf(&b, "    Imported service record · %s\n", outcomeLabel(c.Service))
				}
			}
		}
	}
	if total > shown || len(r.Links) > limit || rootOps > limit {
		fmt.Fprintln(&b, "Showing up to 12 per section. Use --json for every link and request.")
	}
	if unknown > 0 {
		fmt.Fprintln(&b, "Use --evidence to compare tools and operations with declared launch scopes.")
	}
	if !reveal {
		fmt.Fprintln(&b, "Use --include-content to reveal tool names and assignment previews locally.")
	}
	fmt.Fprintln(&b, "Scope describes declared limits. Launch approval does not authorize a child action. Imported outcomes require independent verification.")
	return b.String()
}

func outcomeLabel(state string) string {
	switch state {
	case "reported_changed":
		return "reported a change"
	case "reported_accepted":
		return "reported acceptance"
	case "reported_rejected":
		return "reported rejection"
	case "reported_failed":
		return "reported failure"
	case "identity_mismatch":
		return "identity mismatch, outcome unassigned"
	default:
		return "no matching receipt"
	}
}
