package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Candidate contains only local routing information. It is not part of the
// verification report. Only the provider and parent ID appear in listings.
type Candidate struct {
	Agent, ID, Path, Dir, Parent, Worker string
	Modified                             time.Time
	InitialCommit, Exclusion             string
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
	Sources                           []Candidate
	Skipped, Forks, Helpers, Omitted  int
	SoftLimit                         bool // When true, stop scanning older files at the byte budget instead of failing.
	bytes                             int64
}

const maxMetadataScanBytes = 256 << 20

// AddRoot performs metadata discovery only. It never retains a raw record,
// follows transcript-specified paths, or infers a relationship from a clock.
func (v *Inventory) AddRoot(ctx context.Context, agent, root string) error {
	return v.addRoot(ctx, agent, root, false)
}

// AddRootForHandoff records exact initial metadata, including excluded native
// identities, so copied forks and helpers cannot make a selection look unique.
func (v *Inventory) AddRootForHandoff(ctx context.Context, agent, root string) error {
	return v.addRoot(ctx, agent, root, true)
}

func (v *Inventory) addRoot(ctx context.Context, agent, root string, handoff bool) error {
	type fileEntry struct {
		path string
		info os.FileInfo
	}
	var entries []fileEntry
	err := observe.VisitJSONL(ctx, agent, root, func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("source changed during discovery")
		}
		entries = append(entries, fileEntry{path: path, info: info})
		return nil
	})
	if err != nil {
		return err
	}
	// Scan newest files first so bounded scans always cover active/recent work,
	// then restore lexical path order on appended sources for deterministic output.
	startLen := len(v.Sources)
	slices.SortStableFunc(entries, func(a, b fileEntry) int {
		return b.info.ModTime().Compare(a.info.ModTime())
	})
	defer func() {
		slices.SortStableFunc(v.Sources[startLen:], func(a, b Candidate) int {
			return strings.Compare(a.Path, b.Path)
		})
	}()
	for idx, ent := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if v.bytes >= maxMetadataScanBytes {
			if v.SoftLimit {
				v.Omitted += len(entries) - idx
				return nil
			}
			return fmt.Errorf("metadata scan exceeded 256 MiB, use --file or a smaller --dir")
		}
		path, info := ent.path, ent.info
		c := Candidate{Agent: agent, Path: path, Modified: info.ModTime(), snapshot: info}
		r, err := observe.NewReader(path, 256<<10, 32<<10)
		if err != nil {
			return err
		}
		r.Freeze()
		n, err := observe.NewNormalizer(agent, false)
		if err != nil {
			return err
		}
		var through int64
		var priorRecord bool
		foundMeta := false
		for i := 0; i < 8; i++ {
			if err := ctx.Err(); err != nil {
				n.Close()
				return err
			}
			b, err := r.ReadBatch()
			if err != nil {
				n.Close()
				return err
			}
			v.bytes += b.ReadThrough - through
			through = b.ReadThrough
			if v.bytes > maxMetadataScanBytes {
				n.Close()
				if v.SoftLimit {
					v.Omitted += len(entries) - idx
					return nil
				}
				return fmt.Errorf("metadata scan exceeded 256 MiB, use --file or a smaller --dir")
			}
			for _, record := range b.Records {
				if handoff {
					found, err := c.initialMetadata(record, priorRecord)
					if err != nil {
						n.Close()
						return err
					}
					priorRecord = true
					if found {
						if !c.Unchanged() {
							n.Close()
							return fmt.Errorf("source changed during discovery")
						}
						v.Sources = append(v.Sources, c)
						foundMeta = true
						break
					}
					continue
				}
				for _, e := range n.Normalize(record, time.Time{}) {
					if e.SessionID == "" || e.WorkingDirectory == "" {
						continue
					}
					if agent == "codex" && e.Kind != "session.metadata" {
						continue
					}
					if e.ForkedFromID != "" || e.AgentContext.ForkedFromID != "" {
						v.Forks++
						foundMeta = true
						break
					}
					if e.AgentContext.SubagentKind != "" {
						v.Helpers++
						foundMeta = true
						break
					}
					if !c.Unchanged() {
						n.Close()
						return fmt.Errorf("source changed during discovery, retry")
					}
					if len(e.SessionID) > 256 || !filepath.IsAbs(e.WorkingDirectory) {
						v.Skipped++
						foundMeta = true
						break
					}
					c.ID = e.SessionID
					c.Dir = filepath.Clean(e.WorkingDirectory)
					c.Parent = e.AgentContext.ParentThreadID
					c.Worker = e.AgentContext.AgentID
					v.Sources = append(v.Sources, c)
					foundMeta = true
					break
				}
				if foundMeta {
					break
				}
			}
			if foundMeta || !b.HasMore {
				break
			}
		}
		n.Close()
		if !foundMeta {
			v.Skipped++
		}
	}
	return nil
}

// Only routing fields are decoded here. The frozen reader bounds this scan to
// 256 KiB per source, with no prompt or tool payload normalization.
func (c *Candidate) initialMetadata(record observe.Record, priorRecord bool) (bool, error) {
	var row struct {
		Type      string          `json:"type"`
		ID        string          `json:"sessionId"`
		Dir       string          `json:"cwd"`
		Worker    string          `json:"agentId"`
		Sidechain bool            `json:"isSidechain"`
		Fork      string          `json:"forkedFromId"`
		Commit    string          `json:"gitCommit"`
		Payload   json.RawMessage `json:"payload"`
	}
	if record.Diagnostic != "" || json.Unmarshal(record.Data, &row) != nil || row.Type == "" {
		return false, fmt.Errorf("incomplete source metadata")
	}
	if c.Agent == "codex" {
		if row.Type != "session_meta" {
			return false, nil
		}
		var m struct {
			ID           string          `json:"id"`
			Dir          string          `json:"cwd"`
			Parent       string          `json:"parent_thread_id"`
			Fork         string          `json:"forked_from_id"`
			HistoryStart *uint64         `json:"subagent_history_start_ordinal"`
			Source       json.RawMessage `json:"source"`
			Git          struct {
				Commit string `json:"commit_hash"`
			} `json:"git"`
		}
		if json.Unmarshal(row.Payload, &m) != nil || m.ID == "" || m.Dir == "" {
			return false, fmt.Errorf("incomplete source metadata")
		}
		c.ID, c.Dir, c.Parent, c.InitialCommit = m.ID, m.Dir, m.Parent, m.Git.Commit
		var source map[string]json.RawMessage
		_ = json.Unmarshal(m.Source, &source)
		switch {
		case m.Fork != "" || m.HistoryStart != nil || priorRecord:
			c.Exclusion = "inherited"
		case source["subagent"] != nil || m.Parent != "":
			c.Exclusion = "helper"
		}
	} else {
		if row.Worker != "" {
			c.Worker = row.Worker
		}
		switch {
		case row.Fork != "":
			c.Exclusion = "inherited"
		case c.Exclusion == "" && (row.Sidechain || row.Worker != ""):
			c.Exclusion = "helper"
		}
		if row.ID != "" {
			if c.ID != "" && c.ID != row.ID {
				c.Exclusion = "inherited"
			}
			c.ID = row.ID
		}
		if row.Dir != "" && c.Dir == "" {
			c.Dir, c.InitialCommit = row.Dir, row.Commit
		}
		if row.ID == "" || row.Dir == "" {
			return false, nil
		}
		if c.Dir != row.Dir {
			c.Exclusion = "inherited"
		}
	}
	if !filepath.IsAbs(c.Dir) || len(c.ID) > 256 {
		c.Exclusion = "invalid"
	}
	return true, nil
}
