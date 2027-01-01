package index

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// CommandCoverage counts indexed observations, not unique executions.
type CommandCoverage struct {
	Candidates  int `json:"candidates"`
	Compared    int `json:"compared"`
	Changed     int `json:"changed"`
	Unavailable int `json:"unavailable"`
	Unsupported int `json:"unsupported"`
}

// SearchCommand is an explicit content read. Apply the metadata limit before
// replay so even an absent command cannot trigger an unbounded list of reads.
func (s *Store) SearchCommand(ctx context.Context, q Query, command string) ([]Hit, CommandCoverage, error) {
	var coverage CommandCoverage
	if !q.FailuresOnly || q.IncludeArchived || strings.TrimSpace(command) == "" {
		return nil, coverage, errors.New("command search requires a command and current failures")
	}
	hits, err := s.Search(ctx, q)
	if err != nil {
		return nil, coverage, err
	}
	coverage.Candidates = len(hits)
	bySource := make(map[Source]map[Position]int)
	for i, h := range hits {
		if h.Kind != "tool.result" || h.Inherited || h.Request == nil || (h.Provider != "claude" && h.Provider != "codex") {
			coverage.Unsupported++
			continue
		}
		if bySource[h.Source] == nil {
			bySource[h.Source] = make(map[Position]int)
		}
		bySource[h.Source][h.Position] = i
	}

	// One Search snapshot supplies the same checkpoint for every current
	// hit in a source. Keep only comparison outcomes until it is verified.
	matched := make([]bool, len(hits))
	for _, h := range hits {
		positions := bySource[h.Source]
		if len(positions) == 0 {
			continue
		}
		delete(bySource, h.Source)
		cp := Checkpoint{Generation: h.Generation, Through: h.Through, Digest: h.digest}
		compared := make(map[int]bool)
		_, n, err := replay(ctx, h.Source, cp, func(e observe.Event) {
			if e.Kind != "tool.result" || !e.Failed() || e.PartialRecord || e.Inherited {
				return
			}
			event := metadata(e)
			i, ok := positions[event.Position]
			if !ok || event.Request == nil || *event.Request != *hits[i].Request || event.SessionKey != hits[i].SessionKey {
				return
			}
			if cmd, ok := shellCommand(e.Agent, e.Call.Request); ok {
				compared[i] = cmd == command
			}
		})
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return nil, CommandCoverage{}, ctx.Err()
			case errors.Is(err, observe.ErrPrefixChanged):
				coverage.Changed += len(positions)
			default:
				coverage.Unavailable += len(positions)
			}
			continue
		}
		n.Close()
		current, err := s.Progress(ctx, h.Source)
		if err != nil {
			return nil, CommandCoverage{}, err
		}
		if current != cp {
			coverage.Changed += len(positions)
			continue
		}
		coverage.Compared += len(compared)
		coverage.Unsupported += len(positions) - len(compared)
		for i, match := range compared {
			matched[i] = match
		}
	}
	out := hits[:0]
	for i, hit := range hits {
		if matched[i] {
			out = append(out, hit)
		}
	}
	return out, coverage, ctx.Err()
}

func shellCommand(provider string, request *observe.Event) (string, bool) {
	if request == nil || !request.ContentCaptured || request.ContentClipped {
		return "", false
	}
	var key string
	switch {
	case provider == "claude" && request.ToolName == "Bash":
		key = "command"
	case provider == "codex" && (request.ToolName == "exec_command" || request.ToolName == "functions.exec_command"):
		key = "cmd"
	default:
		return "", false
	}
	// Reject duplicate keys instead of accepting a decoder's last value.
	dec := json.NewDecoder(strings.NewReader(request.Content))
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return "", false
	}
	var command string
	for dec.More() {
		name, err := dec.Token()
		var raw json.RawMessage
		if err != nil || dec.Decode(&raw) != nil {
			return "", false
		}
		if name == key {
			if command != "" || json.Unmarshal(raw, &command) != nil || strings.TrimSpace(command) == "" {
				return "", false
			}
		}
	}
	if _, err := dec.Token(); err != nil || strings.TrimSpace(request.Content[dec.InputOffset():]) != "" {
		return "", false
	}
	return command, command != ""
}
