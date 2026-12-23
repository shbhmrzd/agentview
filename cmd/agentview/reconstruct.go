package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/audit"
)

// Quote untrusted text, including terminal control and formatting characters.
func preview(c audit.Candidate) string {
	if c.Preview == "" {
		return ""
	}
	text := " " + strconv.Quote(c.Preview)
	if c.Clipped {
		text += " [clipped]"
	}
	return text
}

func reconstructionSummary(r audit.Reconstruction, reveal bool) string {
	var b strings.Builder
	instructions := make(map[int]audit.Candidate, len(r.Instructions))
	for _, u := range r.Instructions {
		instructions[u.Position] = u
	}
	counts := map[string]int{}
	delegations := 0
	for _, c := range r.Calls {
		counts[c.Decision.State]++
		if c.Kind == "delegation" {
			delegations++
		}
	}
	fmt.Fprintf(&b, "Recorded work · User messages %d · Requests %d · Delegations %d\n", len(instructions), len(r.Calls), delegations)
	fmt.Fprintf(&b, "Permission evidence · %d accepted · %d rejected · %d unresolved · %d unknown\n", counts["accept"], counts["reject"], counts["unresolved"], counts["unknown"])
	if len(r.Gaps) > 0 {
		fmt.Fprintf(&b, "Incomplete history · %d gaps beginning at #%d\n", len(r.Gaps), r.Gaps[0])
	}
	if len(r.Calls) == 0 {
		fmt.Fprintln(&b, "No tool requests recorded.")
		if len(r.Instructions) > 0 {
			u := r.Instructions[len(r.Instructions)-1]
			fmt.Fprintf(&b, "Latest user message #%d%s\n", u.Position, preview(u))
		}
	}
	// Keep late denials and delegated work visible in long transcripts.
	const limit = 12
	shown := 0
	lastUser, lastEarlier := -1, -1
	for priority := 0; priority <= 2 && shown < limit; priority++ {
		for _, c := range r.Calls {
			rank := 2
			if c.Decision.State == "reject" || c.Decision.State == "unresolved" {
				rank = 0
			} else if c.Kind == "delegation" || c.Context.Elevation == "requested" || c.Operation != "" && c.Operation != "unknown" {
				rank = 1
			}
			if len(r.Calls) <= limit {
				rank = 0
			}
			if rank != priority {
				continue
			}
			if lastUser != c.PrecedingUser || lastEarlier != c.EarlierUser {
				if u, ok := instructions[c.PrecedingUser]; ok {
					fmt.Fprintf(&b, "\nPreceding user message #%d%s\n", u.Position, preview(u))
				} else {
					if prior, ok := instructions[c.EarlierUser]; ok {
						fmt.Fprintf(&b, "\nEarlier message #%d%s · gap prevents linking it to this request\n", prior.Position, preview(prior))
					} else {
						fmt.Fprintln(&b, "\nNo preceding user message established")
					}
				}
				lastUser, lastEarlier = c.PrecedingUser, c.EarlierUser
			}
			fmt.Fprintf(&b, "  #%d %s", c.Request, c.Kind)
			if c.Operation != "" {
				fmt.Fprintf(&b, " · operation %s", c.Operation)
			}
			if c.Tool != "" {
				fmt.Fprintf(&b, " %q", c.Tool)
			}
			if c.Kind == "delegation" {
				if c.Assignment == nil {
					fmt.Fprint(&b, " · assignment unavailable")
				} else if reveal {
					fmt.Fprint(&b, " · assignment", preview(*c.Assignment))
				} else {
					fmt.Fprint(&b, " · assignment recorded")
				}
			}
			if c.Result > 0 {
				fmt.Fprintf(&b, " → result #%d (%s)\n", c.Result, strings.ReplaceAll(c.Outcome, "_", " "))
			} else {
				fmt.Fprintln(&b, " → no result observed")
			}
			d := c.Decision
			state := d.State
			if state == "accept" || state == "reject" {
				state += "ed"
			}
			fmt.Fprintf(&b, "     Permission %s", state)
			for _, v := range []string{d.Source, d.Mechanism, d.Scope} {
				if v != "" {
					fmt.Fprintf(&b, " · %s", strings.ReplaceAll(v, "_", " "))
				}
			}
			if d.Position > 0 {
				fmt.Fprintf(&b, " at #%d", d.Position)
			}
			fmt.Fprintln(&b)
			if c.ContextAt > 0 {
				fmt.Fprintf(&b, "     Settings #%d", c.ContextAt)
				if c.Context.ApprovalPolicy != "" {
					fmt.Fprintf(&b, " · approval policy %s", c.Context.ApprovalPolicy)
				}
				if c.Context.Sandbox != "" {
					fmt.Fprintf(&b, " · sandbox %s", c.Context.Sandbox)
				}
				if c.Context.PermissionMode != "" {
					fmt.Fprintf(&b, " · permission mode %s", c.Context.PermissionMode)
				}
				fmt.Fprintln(&b)
			}
			if c.Context.Elevation == "requested" {
				fmt.Fprintln(&b, "     Elevated access requested")
			}
			shown++
			if shown == limit {
				break
			}
		}
	}
	if shown < len(r.Calls) {
		fmt.Fprintf(&b, "\nShowing %d of %d requests. Use --json for the full sequence.\n", shown, len(r.Calls))
	}
	if !reveal {
		fmt.Fprintln(&b, "\nUse --include-content to reveal local objective previews and tool names.")
	}
	fmt.Fprintln(&b, "A nearby message suggests context. Settings and results alone cannot establish authorization or completion.")
	return b.String()
}
