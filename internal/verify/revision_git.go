package verify

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

var (
	// Match the dashboard's explicit unscoped porcelain-v2 status. No
	// remaining row is allowed, including a changed or untracked file.
	cleanRevision           = regexp.MustCompile(`^# branch\.oid ([0-9a-f]{40}|[0-9a-f]{64})\n# branch\.head [^[:space:][:cntrl:]]+(\n# branch\.upstream [^[:space:][:cntrl:]]+(\n# branch\.ab \+([0-9]+|\?) -([0-9]+|\?))?)?\n?$`)
	directRevisionTest      = regexp.MustCompile(`^go test( -run [A-Za-z][A-Za-z0-9_]*)?( \.(/[\w-]+)*(/\.\.\.)?)?$`)
	revisionDir             = regexp.MustCompile(`^/[a-zA-Z0-9_./-]{0,511}$`)
	revisionHeader          = regexp.MustCompile(`^(Chunk ID: [\w-]+|Wall time: [0-9]+(\.[0-9]+)? seconds?|Original token count: [0-9]+)$`)
	revisionExit            = regexp.MustCompile(`^(Process exited with code |Exit code: ?|Exit code )(-?[0-9]+)$`)
	revisionDuplicateHeader = regexp.MustCompile(`(?m)^(Output:|Final output:|Process exited with code |Exit code[: ])`)
	revisionTruncation      = regexp.MustCompile(`(?m)^(Warning: truncated output|.{0,12}Output truncated\b|Process running with session|Command running in background)|…[0-9]+ tokens truncated…`)
)

func revisionStatus(command string) bool {
	command, ok := strings.CutPrefix(command, "git ")
	if !ok {
		return false
	}
	command = strings.TrimPrefix(command, "--no-optional-locks ")
	tokens := strings.Split(command, " ")
	if len(tokens) != 5 || tokens[0] != "status" {
		return false
	}
	var flags uint8
	for _, flag := range tokens[1:] {
		switch flag {
		case "--porcelain=v2":
			flags |= 1
		case "-b", "--branch":
			flags |= 2
		case "-uall", "--untracked-files=all":
			flags |= 4
		case "--ignore-submodules=none":
			flags |= 8
		}
	}
	return flags == 15
}

// Restrict both literal argument and result objects. Unknown fields can
// represent background execution, output limits, or another exit status.
func revisionFields(raw, allowed string) map[string]string {
	data := uniqueObject(raw)
	keys := strings.Fields(allowed)
	fields := make(map[string]string, len(data))
	for key, v := range data {
		if !slices.Contains(keys, key) {
			return nil
		}
		switch key {
		case "exit_code", "yield_time_ms", "timeout", "max_output_tokens", "original_token_count":
			n, err := strconv.ParseInt(string(v), 10, 64)
			if err != nil || n < 0 && key != "exit_code" {
				return nil
			}
			fields[key] = string(v)
		case "wall_time_seconds":
			if n, err := strconv.ParseFloat(string(v), 64); err != nil || n < 0 {
				return nil
			}
		default:
			var s string
			if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
				return nil
			}
			fields[key] = s
		}
	}
	return fields
}

const maxRevisionOutput = 65536

// Validate the native exit envelope before reading command output. A running
// process, extra status fields or a second exit marker leave the result open.
func revisionOutput(result *observe.Event) (string, bool) {
	raw, o := result.Content, result.Outcome
	if o == nil || len(raw) > maxRevisionOutput || revisionTruncation.MatchString(raw) {
		return "", false
	}
	if result.Agent == "claude" {
		return raw, result.NativeType == "user" && o.Basis == "native_is_error" && result.IsError != nil &&
			(o.Status == "success" && !*result.IsError || o.Status == "failure" && *result.IsError)
	}
	if result.NativeType != "response_item:function_call_output" || o.ExitCode == nil ||
		(o.Status != "success" || *o.ExitCode != 0) && (o.Status != "failure" || *o.ExitCode == 0) {
		return "", false
	}
	code := strconv.Itoa(*o.ExitCode)
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		data := revisionFields(raw, "exit_code output chunk_id wall_time_seconds original_token_count")
		output, ok := data["output"]
		return output, ok && data["exit_code"] == code && !revisionTruncation.MatchString(output)
	}
	rows := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	found := false
	headers := map[string]bool{}
	for i, row := range rows {
		if i > 4 {
			break
		}
		if row == "Output:" || row == "Final output:" {
			out := strings.Join(rows[i+1:], "\n")
			return out, found && !revisionDuplicateHeader.MatchString(out)
		}
		if match := revisionExit.FindStringSubmatch(row); match != nil {
			if found || match[2] != code {
				break
			}
			found = true
		} else {
			key, _, _ := strings.Cut(row, ":")
			if headers[key] || !revisionHeader.MatchString(row) {
				break
			}
			headers[key] = true
		}
	}
	return "", false
}

func (c *revisionCall) readShell(q, r *observe.Event) bool {
	if q.ToolName != "Bash" && q.ToolName != "exec_command" && q.ToolName != "functions.exec_command" {
		return true
	}
	if len(q.Content) > 4096 {
		return false
	}
	if q.Agent == "codex" {
		if q.ToolName == "Bash" || q.NativeType != "response_item:function_call" {
			return false
		}
		args := revisionFields(q.Content, "cmd workdir yield_time_ms max_output_tokens")
		c.command = args["cmd"]
		if explicit, ok := args["workdir"]; ok {
			c.dir = explicit
		}
	} else {
		if q.ToolName != "Bash" || q.NativeType != "assistant" {
			return false
		}
		args := revisionFields(q.Content, "command timeout description")
		c.command = args["command"]
	}
	out, ok := revisionOutput(r)
	if !ok || c.command == "" || len(c.command) > 512 {
		return false
	}
	if !revisionDir.MatchString(c.dir) || path.Clean(c.dir) != c.dir {
		c.dir = ""
	}
	if revisionStatus(c.command) && !r.Failed() {
		c.status = true
		m := cleanRevision.FindStringSubmatch(strings.ReplaceAll(out, "\r\n", "\n"))
		if len(m) > 0 && strings.Trim(m[1], "0") != "" {
			c.oid = m[1]
		}
	}
	return true
}
