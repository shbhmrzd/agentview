package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"slices"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

type TreeReport struct {
	GitHub   *GitHubEvidence   `json:"github,omitempty"`
	Version  int               `json:"version"`
	Agent    string            `json:"agent"`
	Sources  []string          `json:"sources"`
	Links    []verify.TreeLink `json:"links"`
	Nodes    []TreeNode        `json:"nodes"`
	Unlinked []int             `json:"unlinked"`
}

type TreeNode struct {
	Source       int         `json:"source"`
	Via          []Position  `json:"via"`
	Gaps         []int       `json:"gaps"`
	Instructions []Candidate `json:"instructions"`
	Calls        []TreeCall  `json:"calls"`
}

type TreeCall struct {
	RecordedCall
	Scope ScopeResult `json:"scope"`
	// Blocked identifies an earlier launch outside its own inherited scope.
	Blocked  *Position `json:"blocked_launch,omitempty"`
	Rejected *Position `json:"rejected_launch,omitempty"`
	Service  string    `json:"service_outcome"`
}

// Tree compares user-selected, same-provider sources. Related files are
// numbered by argument order, never by timestamps or project names.
func Tree(ctx context.Context, agent, path, session string, related []string, bundlePath string, reveal bool) (TreeReport, error) {
	if session == "" || len(related) == 0 || len(related) > maxScopeDepth {
		return TreeReport{}, errors.New("expected a root session and 1 to 32 related files")
	}
	b, err := readBundle(bundlePath)
	if err != nil {
		return TreeReport{}, err
	}
	paths := append([]string{path}, related...)
	identities := make([]os.FileInfo, len(paths))
	var size int64
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxAuditBytes-size {
			return TreeReport{}, errors.New("expected regular session files up to 64 MiB combined")
		}
		for _, earlier := range identities[:i] {
			if os.SameFile(earlier, info) {
				return TreeReport{}, errors.New("duplicate source file")
			}
		}
		identities[i] = info
		size += info.Size()
	}
	tree := TreeReport{Version: 1, Agent: agent, Unlinked: []int{}}
	events := make([][]observe.Event, len(paths))
	reports := make([]Reconstruction, len(paths))
	count := 0
	for i, path := range paths {
		r := reconstructionReader{reveal: reveal, pending: map[string]int{}, report: Reconstruction{Instructions: []Candidate{}, Gaps: []int{}}}
		h := sha256.New()
		owner := ""
		if i == 0 {
			owner = session
		}
		_, err := scanSession(ctx, agent, path, owner, func(first int, row []observe.Event, data []byte) error {
			count += len(row)
			if count > maxEvents {
				return errors.New("combined event limit exceeded")
			}
			if err := r.row(first, row, data); err != nil {
				return err
			}
			// Bind the evidence to ordered JSONL records, normalizing line endings.
			h.Write(data)
			h.Write([]byte{'\n'})
			for _, ev := range row {
				if bookkeeping(ev) {
					ev.Kind = "record.ignored"
				}
				events[i] = append(events[i], ev)
			}
			return nil
		}, true)
		if err != nil {
			return TreeReport{}, err
		}
		reports[i] = r.report
		tree.Sources = append(tree.Sources, hex.EncodeToString(h.Sum(nil)))
	}
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !os.SameFile(info, identities[i]) || !info.ModTime().Equal(identities[i].ModTime()) || info.Size() != identities[i].Size() {
			return TreeReport{}, errors.New("a related snapshot changed during review")
		}
	}
	tree.Links, err = verify.LinkDelegationTree(ctx, events)
	if err != nil {
		return TreeReport{}, err
	}
	if err := tree.compare(ctx, b, reports, events); err != nil {
		return TreeReport{}, err
	}
	return tree, nil
}

func (tree *TreeReport) compare(ctx context.Context, b reviewBundle, reports []Reconstruction, events [][]observe.Event) error {
	order := []int{0}
	paths := map[int][]Position{0: {}}
	launches := map[Position]bool{}
	for _, link := range tree.Links {
		if link.Child == 0 {
			continue
		}
		p := Position{link.Parent, link.Request}
		launches[p] = true
		paths[link.Child] = append(slices.Clone(paths[link.Parent]), p)
		order = append(order, link.Child)
	}
	ids := map[Position]string{}
	for i, r := range reports {
		if _, ok := paths[i]; !ok {
			tree.Unlinked = append(tree.Unlinked, i)
			continue
		}
		if i == 0 {
			continue
		}
		for _, c := range r.Calls {
			ids[Position{i, c.Request}] = events[i][c.Request-1].ToolCallID
		}
	}
	idx, outcomes, err := b.evaluate(tree.Agent, tree.Sources, launches, ids)
	if err != nil {
		return err
	}
	// A child can never repair the fact that its parent was outside scope
	// when launching it. Keep that separate from a native launch rejection.
	prior := map[Position]TreeCall{}
	for _, i := range order {
		r := reports[i]
		node := TreeNode{Source: i, Via: paths[i], Gaps: r.Gaps, Instructions: r.Instructions, Calls: []TreeCall{}}
		var blocked, rejected *Position
		for _, edge := range node.Via {
			launch := prior[edge]
			if blocked == nil && launch.Scope.Status == "outside_scope" {
				blocked = &edge
			}
			if rejected == nil && launch.Decision.State == "reject" {
				rejected = &edge
			}
		}
		for _, c := range r.Calls {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := Position{i, c.Request}
			tool := events[i][c.Request-1].ToolName
			a := TreeCall{RecordedCall: c, Scope: ScopeResult{Status: "not_applicable", Reason: "root"}, Service: "unobserved", Blocked: blocked, Rejected: rejected}
			if i != 0 {
				a.Scope = idx.assess(node.Via, tool, c.Operation)
				if a.Scope.Status == "within_scope" && blocked != nil {
					a.Scope = ScopeResult{Status: "outside_scope", Reason: "launch_outside_scope", Boundary: prior[*blocked].Scope.Boundary}
				}
				if outcome, ok := outcomes[p]; ok {
					a.Service = outcome
				}
			}
			if launches[p] {
				a.Kind = "delegation"
				prior[p] = a
			}
			node.Calls = append(node.Calls, a)
		}
		tree.Nodes = append(tree.Nodes, node)
	}
	return ctx.Err()
}
