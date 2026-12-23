package audit

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

const maxAuditBytes = 64 * 1024 * 1024

// Source contains the metadata-only projection of one selected transcript.
type Source struct {
	Events    []Request
	Positions int
	Gaps      int
	Origin    map[int]int // result position to its unique earlier request
}

// ReadSession reads one explicitly selected Claude or Codex JSONL session.
// It retains only normalized tool names, positions, and explicit result status.
func ReadSession(ctx context.Context, agent, path, session string) (Source, error) {
	return readSession(ctx, agent, path, session, nil)
}

// visit receives one normalized row and its first position after validation.
// Callers must discard all observations if the snapshot fails a later check.
type rowVisitor func(int, []observe.Event, []byte) error

func readSession(ctx context.Context, agent, path, session string, visit rowVisitor) (Source, error) {
	return scanSession(ctx, agent, path, session, visit, false)
}

// Tree scans normalize the launch evidence in the same pass as the report.
// Only explicitly supplied related sources may discover their owner.
func scanSession(ctx context.Context, agent, path, session string, visit rowVisitor, tree bool) (Source, error) {
	var out Source
	if ctx == nil {
		return out, errors.New("context is required")
	}
	if agent != "claude" && agent != "codex" {
		return out, errors.New("audit supports only Claude and Codex JSONL")
	}
	if path == "" || session == "" && !tree {
		return out, errors.New("an explicit file and exact session ID are required")
	}
	before, e := os.Stat(path)
	if e != nil {
		return out, errors.New("cannot open selected source")
	}
	if !before.Mode().IsRegular() {
		return out, errors.New("source must be a regular file")
	}
	if before.Size() > maxAuditBytes {
		return out, errors.New("source exceeds 64 MiB")
	}
	r, e := observe.NewReader(path, observe.MaxRecordBytes, observe.DefaultBatchBytes)
	if e != nil {
		return out, errors.New("cannot open selected source")
	}
	r.Freeze()
	n, e := observe.NewNormalizer(agent, tree || visit != nil)
	if e != nil {
		return out, errors.New("cannot open selected source")
	}
	defer n.Close()
	out.Origin = make(map[int]int)
	position := 0
	found := false
	// IDs are tracked over the entire selected session, including completed pairs.
	ids := map[string]struct{}{}
	requests := map[string]Request{}
	for {
		if e := ctx.Err(); e != nil {
			return Source{}, e
		}
		batch, readErr := r.ReadBatch()
		for _, rec := range batch.Records {
			if ctx.Err() != nil {
				return Source{}, ctx.Err()
			}
			if rec.Diagnostic != "" {
				return Source{}, errors.New("source contains an unreadable or changed record")
			}
			events := n.Normalize(rec, time.Unix(0, 0).UTC())
			first := position + 1
			for i, ev := range events {
				position++
				if position > maxEvents {
					return Source{}, errors.New("source exceeds 100000 events")
				}
				out.Positions = position
				if tree && session == "" && ev.SessionID != "" {
					session = ev.SessionID
				}
				if ev.SessionID != "" && ev.SessionID != session {
					return Source{}, errors.New("selected file contains a different session")
				}
				if session != "" && ev.SessionID == session {
					found = true
				}
				// Older Codex function outputs can have a native item ID but no
				// call ID. Only reconstruction can represent this as an explicit
				// evidence gap. Never guess a match or consume a pending request.
				if visit != nil && ev.SessionID == session && agent == "codex" &&
					ev.Kind == "tool.result" && ev.NativeType == "response_item:function_call_output" &&
					ev.ToolCallID == "" && strings.TrimSpace(ev.NativeID) != "" {
					ev.Kind = "record.unsupported"
					events[i] = ev
				}
				if ev.UninterpretedRecord() {
					out.Events = append(out.Events, Request{Position: position})
					out.Gaps++
					continue
				}
				if ev.SessionID == "" || ev.SessionID != session {
					if ev.Kind == "tool.requested" || ev.Kind == "tool.result" {
						return Source{}, errors.New("tool event has no session identity")
					}
					continue
				}
				switch ev.Kind {
				case "tool.requested":
					if strings.TrimSpace(ev.ToolCallID) == "" || strings.TrimSpace(ev.ToolName) == "" || len(ev.ToolName) > 256 {
						return Source{}, errors.New("tool request lacks a stable ID or name")
					}
					if _, ok := ids[ev.ToolCallID]; ok {
						return Source{}, errors.New("ambiguous reused tool ID")
					}
					ids[ev.ToolCallID] = struct{}{}
					req := Request{Position: position, Tool: ev.ToolName}
					requests[ev.ToolCallID] = req
					out.Events = append(out.Events, req)
				case "tool.result":
					if ev.ToolCallID == "" {
						return Source{}, errors.New("tool result lacks a stable ID")
					}
					req, ok := requests[ev.ToolCallID]
					if !ok {
						return Source{}, errors.New("result has no unique prior request")
					}
					check := "unknown"
					if ev.IsError != nil {
						if *ev.IsError {
							check = "failed"
						} else {
							check = "passed"
						}
					}
					out.Origin[position] = req.Position
					out.Events = append(out.Events, Request{Position: position, Tool: req.Tool, Check: check})
					delete(requests, ev.ToolCallID)
				}
			}
			if visit != nil {
				if err := visit(first, events, rec.Data); err != nil {
					return Source{}, err
				}
			}
		}
		if readErr != nil {
			return Source{}, errors.New("cannot read selected source")
		}
		if !batch.HasMore {
			if batch.PendingBytes != 0 || batch.Discarding || batch.ReadThrough != before.Size() {
				return Source{}, errors.New("incomplete or changed source, use a stable newline-terminated snapshot")
			}
			break
		}
	}
	if !found {
		return Source{}, errors.New("exact session ID not found")
	}
	after, e := os.Stat(path)
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return Source{}, errors.New("source changed during inspection")
	}
	return out, nil
}
