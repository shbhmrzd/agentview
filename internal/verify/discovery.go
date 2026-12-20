package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Candidate contains only local routing information. It is not part of the
// verification report. Only the provider and parent ID appear in listings.
type Candidate struct {
	Agent, ID, Path, Dir, Parent, Worker string
	Modified                             time.Time
	snapshot                             os.FileInfo
}

func (c Candidate) Unchanged() bool {
	f, err := os.Lstat(c.Path)
	return err == nil && os.SameFile(f, c.snapshot) && f.Size() == c.snapshot.Size() && f.ModTime().Equal(c.Modified)
}
func (c Candidate) IsChild() bool {
	return c.Parent != "" || c.Worker != "" || c.Agent == "claude" && filepath.Base(filepath.Dir(c.Path)) == "subagents"
}
func (c Candidate) ChildOf(p Candidate) bool {
	if c.Agent != p.Agent || p.IsChild() || !c.IsChild() || c.Path == p.Path {
		return false
	}
	if c.Agent == "codex" {
		return c.Parent == p.ID && c.ID != p.ID
	}
	// Provider layout is a discovery hint. Actual links still require the
	// parent's tool receipt and the native identity from the complete transcript.
	return c.ID == p.ID || filepath.Dir(c.Path) == filepath.Join(strings.TrimSuffix(p.Path, ".jsonl"), "subagents")
}

type Inventory struct {
	Sources                 []Candidate
	Skipped, Forks, Helpers int
	bytes                   int64
}

// AddRoot performs metadata discovery only. It never retains a raw record,
// follows transcript-specified paths, or infers a relationship from a clock.
func (v *Inventory) AddRoot(ctx context.Context, agent, root string) error {
	return observe.VisitJSONL(ctx, agent, root, func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("source changed during discovery")
		}
		c := Candidate{Agent: agent, Path: path, Modified: info.ModTime(), snapshot: info}
		r, err := observe.NewReader(path, 256<<10, 16<<10)
		if err != nil {
			return err
		}
		r.Freeze()
		n, err := observe.NewNormalizer(agent, false)
		if err != nil {
			return err
		}
		defer n.Close()
		var through int64
		for i := 0; i < 16; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			b, err := r.ReadBatch()
			if err != nil {
				return err
			}
			v.bytes += b.ReadThrough - through
			through = b.ReadThrough
			if v.bytes > 64<<20 {
				return fmt.Errorf("metadata scan exceeded 64 MiB, use --file or a smaller --dir")
			}
			for _, record := range b.Records {
				for _, e := range n.Normalize(record, time.Time{}) {
					if e.SessionID == "" || e.WorkingDirectory == "" {
						continue
					}
					if agent == "codex" && e.Kind != "session.metadata" {
						continue
					}
					if e.ForkedFromID != "" || e.AgentContext.ForkedFromID != "" {
						v.Forks++
						return nil
					}
					if e.AgentContext.SubagentKind != "" {
						v.Helpers++
						return nil
					}
					if !c.Unchanged() {
						return fmt.Errorf("source changed during discovery, retry")
					}
					if len(e.SessionID) > 256 || !filepath.IsAbs(e.WorkingDirectory) {
						v.Skipped++
						return nil
					}
					c.ID = e.SessionID
					c.Dir = filepath.Clean(e.WorkingDirectory)
					c.Parent = e.AgentContext.ParentThreadID
					c.Worker = e.AgentContext.AgentID
					v.Sources = append(v.Sources, c)
					return nil
				}
			}
			if !b.HasMore {
				break
			}
		}
		v.Skipped++
		return nil
	})
}
