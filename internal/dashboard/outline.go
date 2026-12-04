package dashboard

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func (q historyQuery) outline() bool {
	return q.Kind == "prompts" || q.Kind == "outline"
}

func (h *historyRead) outlineEntry(e observe.Event) (Entry, bool) {
	if e.SessionKey != h.parentSession || e.UninterpretedRecord() {
		h.parentAnchor = ""
	}
	if e.OutlineAnchor == "" {
		return Entry{}, false
	}
	switch e.Kind {
	case "message.user":
		if e.Source.EndOffset == h.lastPromptEnd {
			return Entry{}, false
		}
		label := requestTitle(e.Content)
		if label == "" {
			return Entry{}, false
		}
		h.lastPromptEnd, h.parentAnchor, h.parentSession = e.Source.EndOffset, e.OutlineAnchor, e.SessionKey
		return Entry{Kind: e.Kind, Content: label, Captured: true, PromptAnchor: e.OutlineAnchor}, true
	case "tool.result":
		if h.query.Kind != "prompts" && e.Failed() {
			cmd, dir := outlineCommand(e)
			return Entry{Kind: e.Kind, Tool: e.ToolName, Error: true, Outcome: e.Outcome, Content: cmd, Captured: cmd != "", Workdir: dir, FailureAnchor: e.OutlineAnchor, ParentPromptAnchor: h.parentAnchor}, true
		}
	}
	return Entry{}, false
}

// Only interpret complete arguments of a uniquely paired native shell tool.
// Other failed tools still have a result to navigate to.
func outlineCommand(e observe.Event) (string, string) {
	if e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil {
		return "", ""
	}
	req := e.Call.Request
	if !req.ContentCaptured || req.ContentClipped {
		return "", ""
	}
	var args struct {
		Command string `json:"command"`
		Cmd     string `json:"cmd"`
		Workdir string `json:"workdir"`
	}
	var cmd, dir string
	switch {
	case e.Agent == "codex" && (req.ToolName == "exec_command" || req.ToolName == "functions.exec_command"):
		if json.Unmarshal([]byte(req.Content), &args) == nil {
			cmd, dir = args.Cmd, args.Workdir
		}
	case e.Agent == "claude" && req.ToolName == "Bash":
		if json.Unmarshal([]byte(req.Content), &args) == nil {
			cmd = args.Command
		}
	}
	if strings.TrimSpace(cmd) == "" {
		return "", ""
	}
	return outlineExcerpt(cmd), outlineExcerpt(dir)
}

func outlineExcerpt(value string) string {
	runes := []rune(value)
	if len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return value
}

// A long outline needs only navigation and label evidence. Leave full trace
// metadata (including source paths, call inputs and raw output) for the jump.
func (p historyPage) write(w http.ResponseWriter) {
	if p.Query.Kind != "outline" {
		writeJSON(w, p)
		return
	}
	type row struct {
		Kind               string           `json:"kind"`
		Content            string           `json:"content,omitempty"`
		PromptAnchor       string           `json:"prompt_anchor,omitempty"`
		FailureAnchor      string           `json:"failure_anchor,omitempty"`
		ParentPromptAnchor string           `json:"parent_prompt_anchor,omitempty"`
		Tool               string           `json:"tool,omitempty"`
		Outcome            *observe.Outcome `json:"outcome,omitempty"`
		Error              bool             `json:"error,omitempty"`
		Workdir            string           `json:"workdir,omitempty"`
	}
	rows := make([]row, len(p.Events))
	for i, e := range p.Events {
		rows[i] = row{Kind: e.Kind, Content: e.Content, PromptAnchor: e.PromptAnchor, FailureAnchor: e.FailureAnchor, ParentPromptAnchor: e.ParentPromptAnchor, Tool: e.Tool, Outcome: e.Outcome, Error: e.Error, Workdir: e.Workdir}
	}
	writeJSON(w, struct {
		historyPage
		Events []row `json:"events"`
	}{p, rows})
}
