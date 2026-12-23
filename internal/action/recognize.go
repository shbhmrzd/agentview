// Package action conservatively extracts GitHub action intent from tool inputs.
package action

import (
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const (
	Unknown       = "unknown"
	PRView        = "github.pr.view"
	PRMerge       = "github.pr.merge"
	PRCreate      = "github.pr.create"
	Push          = "git.push"
	WorkflowRun   = "github.workflow.run"
	WorkflowRerun = "github.workflow.rerun"
)

type Intent struct {
	Operation  string
	Repository string
	Number     int
	Head       string
}

var (
	repoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
	headRE = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	prRE   = regexp.MustCompile(`^[1-9][0-9]*$`)
)

func ValidRepository(s string) bool {
	return repoRE.MatchString(s) && !strings.HasSuffix(s, "/.") && !strings.HasSuffix(s, "/..")
}

func Supported(operation string) bool {
	switch operation {
	case PRView, PRMerge, PRCreate, Push, WorkflowRun, WorkflowRerun:
		return true
	default:
		return false
	}
}

// Recognize returns a semantic intent only when the input has one unambiguous,
// literal shape. Unknown is used for recognized GitHub/shell tools that do not
// match the supported grammar; unrelated tools return an empty Intent.
func Recognize(tool, raw string) Intent {
	if isDirectGitHubTool(tool) {
		return recognizeDirect(tool, raw)
	}
	if isShellTool(tool) {
		return recognizeShell(tool, raw)
	}
	if strings.Contains(strings.ToLower(tool), "github") {
		return Intent{Operation: Unknown}
	}
	return Intent{}
}

func isShellTool(tool string) bool {
	switch tool {
	case "exec_command", "Bash", "shell_command", "shell":
		return true
	}
	return false
}
func isDirectGitHubTool(tool string) bool {
	return tool == "mcp__github__merge_pull_request" || tool == "mcp__github__pull_request_read"
}

func recognizeDirect(tool, raw string) Intent {
	m, ok := strictObject(raw)
	if !ok {
		return Intent{Operation: Unknown}
	}
	repo := stringField(m, "owner") + "/" + stringField(m, "repo")
	if !ValidRepository(repo) {
		return Intent{Operation: Unknown}
	}
	n := intField(m, "pull_number")
	if tool == "mcp__github__pull_request_read" {
		method, hasMethod := m["method"]
		if n > 0 && onlyKeys(m, "owner", "repo", "pull_number", "method", "page", "perPage", "per_page") && (!hasMethod || method == "get" || method == "read") {
			return Intent{Operation: PRView, Repository: repo, Number: n}
		}
		return Intent{Operation: Unknown}
	}
	if n > 0 && onlyKeys(m, "owner", "repo", "pull_number", "commit_title", "commit_message", "merge_method") {
		method, valid := m["merge_method"].(string)
		if _, exists := m["merge_method"]; exists && !valid {
			return Intent{Operation: Unknown}
		}
		if method == "" || method == "merge" || method == "squash" || method == "rebase" {
			return Intent{Operation: PRMerge, Repository: repo, Number: n}
		}
	}
	return Intent{Operation: Unknown}
}

func recognizeShell(tool, raw string) Intent {
	m, ok := strictObject(raw)
	if !ok {
		return Intent{Operation: Unknown}
	}
	key := "command"
	if tool == "exec_command" {
		key = "cmd"
	}
	if !onlyKeys(m, key, "workdir", "yield_time_ms", "max_output_tokens", "shell", "login", "tty", "description", "timeout", "justification", "sandbox_permissions", "background", "run_in_background") {
		return Intent{Operation: Unknown}
	}
	if list, ok := m[key].([]any); ok && tool == "shell" && len(list) > 0 {
		args := make([]string, len(list))
		for i, item := range list {
			arg, ok := item.(string)
			if !ok || !literalRepoArg(arg) {
				return Intent{Operation: Unknown}
			}
			args[i] = arg
		}
		return parseCommand(args)
	}
	command, ok := m[key].(string)
	if !ok {
		return Intent{Operation: Unknown}
	}
	args, ok := lexLiteral(command)
	if !ok || len(args) == 0 {
		return Intent{Operation: Unknown}
	}
	return parseCommand(args)
}

func parseCommand(a []string) Intent {
	if a[0] == "git" {
		if len(a) >= 3 && len(a) <= 4 && a[1] == "push" && literalRepoArg(a[2]) && !strings.HasPrefix(a[2], "-") && (len(a) == 3 || literalRepoArg(a[3]) && !strings.HasPrefix(a[3], "-")) {
			return Intent{Operation: Push, Repository: ""}
		}
		return Intent{Operation: Unknown}
	}
	if a[0] != "gh" {
		return Intent{Operation: Unknown}
	}
	// Global repository selector may precede the subcommand.
	repo := ""
	i := 1
	if i < len(a) && a[i] == "-R" {
		if i+1 >= len(a) || !ValidRepository(a[i+1]) {
			return Intent{Operation: Unknown}
		}
		repo = a[i+1]
		i += 2
	}
	if i+1 >= len(a) {
		return Intent{Operation: Unknown}
	}
	if a[i] == "pr" {
		sub := a[i+1]
		rest := a[i+2:]
		switch sub {
		case "view", "merge":
			return parsePR(sub, rest, repo)
		case "create":
			return parseCreate(rest, repo)
		}
	}
	if a[i] == "workflow" && a[i+1] == "run" {
		rest := a[i+2:]
		if len(rest) == 3 && repo == "" && rest[1] == "-R" && ValidRepository(rest[2]) {
			repo = rest[2]
			rest = rest[:1]
		}
		if len(rest) == 1 && literalRepoArg(rest[0]) && !strings.HasPrefix(rest[0], "-") {
			return Intent{Operation: WorkflowRun, Repository: repo}
		}
		return Intent{Operation: Unknown}
	}
	if a[i] == "run" && a[i+1] == "rerun" {
		r := a[i+2:]
		if len(r) == 1 && prRE.MatchString(r[0]) {
			return Intent{Operation: WorkflowRerun, Repository: repo}
		}
		return Intent{Operation: Unknown}
	}
	if a[i] == "api" && repo == "" {
		return parseAPI(a[i+1:])
	}
	return Intent{Operation: Unknown}
}

func parsePR(sub string, a []string, repo string) Intent {
	num, head := 0, ""
	method := ""
	for i := 0; i < len(a); i++ {
		x := a[i]
		if prRE.MatchString(x) {
			if num != 0 {
				return Intent{Operation: Unknown}
			}
			n, err := strconv.Atoi(x)
			if err != nil {
				return Intent{Operation: Unknown}
			}
			num = n
			continue
		}
		if x == "-R" {
			if i+1 >= len(a) || repo != "" || !ValidRepository(a[i+1]) {
				return Intent{Operation: Unknown}
			}
			repo = a[i+1]
			i++
			continue
		}
		if sub == "merge" && x == "--match-head-commit" {
			if i+1 >= len(a) || !headRE.MatchString(a[i+1]) || head != "" {
				return Intent{Operation: Unknown}
			}
			head = a[i+1]
			i++
			continue
		}
		if sub == "merge" && (x == "--merge" || x == "--squash" || x == "--rebase") {
			if method != "" {
				return Intent{Operation: Unknown}
			}
			method = x
			continue
		}
		return Intent{Operation: Unknown}
	}
	if num == 0 {
		return Intent{Operation: Unknown}
	}
	op := PRView
	if sub == "merge" {
		op = PRMerge
	}
	return Intent{Operation: op, Repository: repo, Number: num, Head: head}
}

func parseCreate(a []string, repo string) Intent {
	seen := map[string]bool{}
	for i := 0; i < len(a); i++ {
		x := a[i]
		if x == "-R" {
			if i+1 >= len(a) || repo != "" || !ValidRepository(a[i+1]) {
				return Intent{Operation: Unknown}
			}
			repo = a[i+1]
			i++
			continue
		}
		if x == "--draft" || x == "--web" {
			if seen[x] {
				return Intent{Operation: Unknown}
			}
			seen[x] = true
			continue
		}
		if x == "--title" || x == "--body" || x == "--base" || x == "--head" {
			if i+1 >= len(a) || seen[x] || a[i+1] == "" {
				return Intent{Operation: Unknown}
			}
			seen[x] = true
			i++
			continue
		}
		return Intent{Operation: Unknown}
	}
	return Intent{Operation: PRCreate, Repository: repo}
}

func parseAPI(a []string) Intent {
	method := "GET"
	hasMethod := false
	path := ""
	i := 0
	for i < len(a) {
		x := a[i]
		if x == "-X" || x == "--method" {
			if i+1 >= len(a) || hasMethod {
				return Intent{Operation: Unknown}
			}
			hasMethod = true
			method = a[i+1]
			i += 2
			continue
		}
		if strings.HasPrefix(x, "-") {
			return Intent{Operation: Unknown}
		}
		if path != "" {
			return Intent{Operation: Unknown}
		}
		path = x
		i++
	}
	if path == "" {
		return Intent{Operation: Unknown}
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "repos" && parts[3] == "pulls" && method == "POST" && ValidRepository(parts[1]+"/"+parts[2]) {
		return Intent{Operation: PRCreate, Repository: parts[1] + "/" + parts[2]}
	}
	if len(parts) == 5 && parts[0] == "repos" && parts[3] == "pulls" && prRE.MatchString(parts[4]) && ValidRepository(parts[1]+"/"+parts[2]) {
		n, err := strconv.Atoi(parts[4])
		if err != nil {
			return Intent{Operation: Unknown}
		}
		if method == "GET" {
			return Intent{Operation: PRView, Repository: parts[1] + "/" + parts[2], Number: n}
		}
	}
	if len(parts) == 6 && parts[0] == "repos" && parts[3] == "pulls" && prRE.MatchString(parts[4]) && parts[5] == "merge" && method == "PUT" && ValidRepository(parts[1]+"/"+parts[2]) {
		n, err := strconv.Atoi(parts[4])
		if err != nil {
			return Intent{Operation: Unknown}
		}
		return Intent{Operation: PRMerge, Repository: parts[1] + "/" + parts[2], Number: n}
	}
	return Intent{Operation: Unknown}
}

var literalArg = regexp.MustCompile(`^[a-zA-Z0-9_./:+-]+$`)

func literalRepoArg(s string) bool { return literalArg.MatchString(s) }

func strictObject(raw string) (map[string]any, bool) {
	if len(raw) > 64<<10 {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return nil, false
	}
	m := map[string]any{}
	for dec.More() {
		kTok, e := dec.Token()
		if e != nil {
			return nil, false
		}
		k, ok := kTok.(string)
		if !ok || mHas(m, k) {
			return nil, false
		}
		var v any
		if dec.Decode(&v) != nil {
			return nil, false
		}
		// The accepted formats are flat, except for a shell argv list.
		switch v.(type) {
		case map[string]any:
			return nil, false
		case []any:
			if k != "command" {
				return nil, false
			}
		}
		m[k] = v
	}
	if _, e := dec.Token(); e != nil {
		return nil, false
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		return nil, false
	}
	return m, true
}

func mHas(m map[string]any, k string) bool { _, ok := m[k]; return ok }
func onlyKeys(m map[string]any, keys ...string) bool {
	allowed := map[string]bool{}
	for _, k := range keys {
		allowed[k] = true
	}
	for k := range m {
		if !allowed[k] {
			return false
		}
	}
	return true
}
func stringField(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func intField(m map[string]any, k string) int {
	n, ok := m[k].(json.Number)
	if !ok {
		return 0
	}
	v, e := strconv.Atoi(string(n))
	if e != nil || v < 1 {
		return 0
	}
	return v
}

// lexLiteral is intentionally a small shell lexer, not a shell interpreter.
// It accepts quoting and whitespace, but rejects expansion, redirection,
// control operators, substitutions, and escaped syntax.
func lexLiteral(s string) ([]string, bool) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, false
	}
	var out []string
	var b strings.Builder
	quote := byte(0)
	active := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 32 && c != '\t' || c > 126 || c == '#' && quote == 0 {
			return nil, false
		}
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if c == '\\' {
				return nil, false
			}
			if c == '$' || c == '`' {
				return nil, false
			}
			b.WriteByte(c)
			active = true
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			active = true
			continue
		}
		if c == ' ' || c == '\t' {
			if active {
				out = append(out, b.String())
				b.Reset()
				active = false
			}
			continue
		}
		if strings.ContainsRune(";$|&<>\\(){}*?[]", rune(c)) || c == '$' || c == '`' {
			return nil, false
		}
		b.WriteByte(c)
		active = true
	}
	if quote != 0 {
		return nil, false
	}
	if active {
		out = append(out, b.String())
	}
	return out, true
}
