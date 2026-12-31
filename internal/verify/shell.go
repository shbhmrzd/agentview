package verify

import (
	"path"
	"regexp"
	"sort"
	"strings"
)

// This is a conservative shell tokenizer, not a shell parser. It recognizes
// quoting and the operators that change which command's status is recorded.
// Anything it cannot represent makes a check ambiguous or a command a gap.

type word struct {
	text    string
	expands bool // Unquoted parameter expansion, glob or tilde.
}

type redirect struct{ op, target string }

type segment struct {
	words     []word
	redirects []redirect
}

type lexed struct {
	segments     []segment
	ops          []string // Operators after each segment: &&, ||, |, ;, &.
	substitution bool     // $( or a backtick outside single quotes.
	subshell     bool
	invalid      bool // Unterminated quote or heredoc.
}

func lex(cmd string) lexed {
	// A trailing newline ends the command; it does not start a sequence.
	cmd = strings.TrimRight(cmd, " \t\r\n")
	var p lexed
	var seg segment
	var cur strings.Builder
	inWord, expands := false, false
	var pending *redirect
	flush := func() {
		if !inWord {
			return
		}
		w := word{cur.String(), expands}
		cur.Reset()
		inWord, expands = false, false
		if pending != nil {
			pending.target = w.text
			seg.redirects = append(seg.redirects, *pending)
			pending = nil
			return
		}
		seg.words = append(seg.words, w)
	}
	end := func(op string) {
		flush()
		if pending != nil {
			p.invalid = true
			pending = nil
		}
		p.segments = append(p.segments, seg)
		p.ops = append(p.ops, op)
		seg = segment{}
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		next := byte(0)
		if i+1 < len(cmd) {
			next = cmd[i+1]
		}
		switch {
		case c == '\'':
			j := strings.IndexByte(cmd[i+1:], '\'')
			if j < 0 {
				p.invalid = true
				return p
			}
			cur.WriteString(cmd[i+1 : i+1+j])
			inWord = true
			i += j + 1
		case c == '"':
			inWord = true
			for i++; i < len(cmd) && cmd[i] != '"'; i++ {
				if cmd[i] == '\\' && i+1 < len(cmd) && strings.IndexByte("$`\"\\\n", cmd[i+1]) >= 0 {
					i++
					cur.WriteByte(cmd[i])
					continue
				}
				if cmd[i] == '`' || cmd[i] == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
					p.substitution = true
				}
				if cmd[i] == '$' {
					expands = true
				}
				cur.WriteByte(cmd[i])
			}
			if i >= len(cmd) {
				p.invalid = true
				return p
			}
		case c == '\\':
			if i+1 < len(cmd) {
				i++
				if cmd[i] != '\n' {
					cur.WriteByte(cmd[i])
					inWord = true
				}
			}
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '\n' && len(seg.words) == 0 && len(seg.redirects) == 0 && !inWord && pending == nil:
			// A blank line, or a newline after an operator, adds no command.
		case c == '\n' || c == ';':
			end(";")
		case c == '|':
			if next == '|' {
				i++
				end("||")
			} else {
				end("|")
			}
		case c == '&' && next == '&':
			i++
			end("&&")
		case c == '&' && next == '>':
			flush()
			i++
			op := "&>"
			if i+1 < len(cmd) && cmd[i+1] == '>' {
				i++
				op = "&>>"
			}
			pending = &redirect{op: op}
		case c == '&':
			end("&")
		case c == '>' || c == '<':
			fd := ""
			if inWord && isDigits(cur.String()) {
				fd = cur.String()
				cur.Reset()
				inWord = false
			}
			flush()
			op := fd + string(c)
			if next == c {
				if c == '<' {
					p.invalid = true // Heredocs are not tokenized.
					return p
				}
				op += string(c)
				i++
			}
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				j := i + 2
				for j < len(cmd) && (cmd[j] >= '0' && cmd[j] <= '9' || cmd[j] == '-') {
					j++
				}
				seg.redirects = append(seg.redirects, redirect{op: op + cmd[i+1:j]})
				i = j - 1
				continue
			}
			pending = &redirect{op: op}
		case c == '(' || c == ')':
			flush()
			p.subshell = true
		case c == '`':
			p.substitution = true
			cur.WriteByte(c)
			inWord = true
		case c == '$':
			if next == '(' {
				p.substitution = true
			}
			expands = true
			cur.WriteByte(c)
			inWord = true
		case c == '*' || c == '?' || c == '[' || c == '~' && !inWord:
			expands = true
			cur.WriteByte(c)
			inWord = true
		case c == '#' && !inWord:
			i = len(cmd) // Comment through the end of the command.
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	flush()
	if pending != nil {
		p.invalid = true
	}
	if len(seg.words) > 0 || len(seg.redirects) > 0 {
		p.segments = append(p.segments, seg)
	}
	return p
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// Split leading VAR=value words from the command words.
func splitAssignments(words []word) (env []string, rest []word) {
	i := 0
	for i < len(words) && assignment.MatchString(words[i].text) {
		env = append(env, words[i].text)
		i++
	}
	return env, words[i:]
}

func texts(words []word) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w.text
	}
	return out
}

// Scope identifies what a check covered. Command is set only when the scope
// could not be parsed (a wrapper or an unparsed form); such scopes never match
// another command's scope.
type Scope struct {
	Tool     string   `json:"tool"`
	Workdir  string   `json:"workdir"`
	Packages []string `json:"packages,omitempty"`
	Filters  []string `json:"filters,omitempty"`
	Env      []string `json:"env,omitempty"`
	Command  string   `json:"command,omitempty"`
}

func (s Scope) key() string {
	return strings.Join([]string{s.Tool, s.Workdir, strings.Join(s.Packages, "\x01"), strings.Join(s.Filters, "\x01"), strings.Join(s.Env, "\x01"), s.Command}, "\x00")
}

// Narrow reports whether the scope is narrowed below a full suite run.
// For Go, anything other than an unfiltered ./... run is narrow; for other
// recognized runners, a filter or explicit target path makes it narrow.
// Unparsed scopes are never treated as broad.
func (s Scope) Narrow() bool {
	if s.Command != "" {
		return true
	}
	for _, f := range s.Filters {
		// These selections change the scope key without selecting a subset.
		if strings.HasPrefix(s.Tool, "cargo ") && (f == "--workspace" || f == "--all-targets" || f == "--release" || strings.HasPrefix(f, "--profile=")) {
			continue
		}
		return true
	}
	if isGoTool(s.Tool) {
		return len(s.Packages) != 1 || s.Packages[0] != "./..."
	}
	return len(s.Packages) > 1 || (len(s.Packages) == 1 && s.Packages[0] != "." && s.Packages[0] != "./...")
}

// covers reports whether a broad pass covers a narrower scope of the same
// tool, environment and workdir. Build tags change compiled files, so tagged
// or unrecognized-flag narrow checks are not covered.
func (s Scope) covers(narrow Scope) bool {
	// Cargo's default members and enabled targets depend on manifests
	// outside the recording. Never infer membership from directory alone.
	if strings.HasPrefix(s.Tool, "cargo ") {
		return false
	}
	if s.Narrow() || narrow.Command != "" || s.Tool != narrow.Tool || s.key() == narrow.key() || !path.IsAbs(s.Workdir) || !path.IsAbs(narrow.Workdir) {
		return false
	}
	if strings.Join(s.Env, "\x00") != strings.Join(narrow.Env, "\x00") {
		return false
	}
	if isGoTool(s.Tool) {
		for _, f := range narrow.Filters {
			switch name, _, _ := goFlag(f); name {
			case "-run", "-skip", "-short", "-count":
			default:
				return false // -tags, -list and unrecognized flags change what runs.
			}
		}
	} else {
		for _, f := range narrow.Filters {
			name, _, _ := strings.Cut(f, "=")
			switch name {
			case "-k", "-m", "-x", "--exitfirst", "--maxfail", "--lf", "--last-failed", "--ff", "--failed-first",
				"filter", "-p", "--package", "--bin", "--lib", "--test", "--tests", "--doc", "--example", "--examples",
				"-t", "--testNamePattern", "--testPathPattern", "--test-name-pattern", "-g", "--grep", "--project", "--shard", "--filter",
				"-Dtest", "-Dit.test":
			default:
				return false
			}
		}
	}
	for _, dir := range narrow.packageDirs() {
		if dir.path == "" || !within(dir.path, s.Workdir) {
			return false
		}
	}
	return true
}

type packageDir struct {
	path      string // Empty when the pattern is an import path.
	recursive bool
}

func (s Scope) packageDirs() []packageDir {
	var out []packageDir
	for _, p := range s.Packages {
		if p != "." && p != "./..." && !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../") || !path.IsAbs(s.Workdir) {
			out = append(out, packageDir{})
			continue
		}
		recursive := strings.HasSuffix(p, "/...")
		out = append(out, packageDir{path.Join(s.Workdir, strings.TrimSuffix(p, "/...")), recursive})
	}
	return out
}

func within(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

func resolve(base, dir string) string {
	if path.IsAbs(dir) {
		return path.Clean(dir)
	}
	if base == "" {
		return path.Clean(dir)
	}
	return path.Join(base, dir)
}

// Go flags are accepted only from these lists; any other flag makes the check
// ambiguous, because it may stop tests from running or filter them.
var (
	// Filter flags narrow the scope. The value is whether the flag takes one.
	filterFlags = map[string]bool{"-run": true, "-skip": true, "-short": false, "-tags": true, "-count": true, "-list": true}
	// Flags that leave what runs unchanged. The value is whether the flag takes one.
	plainFlags = map[string]bool{
		"-v": false, "-race": false, "-msan": false, "-asan": false, "-cover": false, "-failfast": false, "-a": false, "-x": false,
		"-trimpath": false, "-work": false, "-linkshared": false, "-benchmem": false, "-fullpath": false, "-json": false,
		"-timeout": true, "-p": true, "-parallel": true, "-cpu": true, "-bench": true, "-benchtime": true,
		"-coverprofile": true, "-covermode": true, "-coverpkg": true, "-o": true, "-ldflags": true, "-gcflags": true,
		"-asmflags": true, "-mod": true, "-modfile": true, "-cpuprofile": true, "-memprofile": true, "-memprofilerate": true,
		"-blockprofile": true, "-blockprofilerate": true, "-mutexprofile": true, "-mutexprofilefraction": true,
		"-outputdir": true, "-trace": true, "-vet": true, "-shuffle": true, "-pkgdir": true, "-overlay": true, "-pgo": true,
		"-installsuffix": true, "-buildmode": true, "-compiler": true, "-gccgoflags": true, "-buildvcs": true,
		"-fuzz": true, "-fuzztime": true, "-fuzzminimizetime": true,
	}
	// Flags under which the recorded status is not the checks' own.
	noRunFlags = map[string]string{
		"-n":        "-n prints commands without running them",
		"-c":        "-c compiles test binaries without running them",
		"-exec":     "-exec runs the binaries through another program",
		"-toolexec": "-toolexec runs the build tools through another program",
		"-vettool":  "-vettool runs another analysis tool",
	}
)

// goFlag normalizes a flag name: "--x" and the test binary spelling
// "-test.x" both become "-x".
func goFlag(text string) (name, value string, hasValue bool) {
	name, value, hasValue = strings.Cut(text, "=")
	if strings.HasPrefix(name, "--") {
		name = name[1:]
	}
	if rest, ok := strings.CutPrefix(name, "-test."); ok {
		name = "-" + rest
	}
	return name, value, hasValue
}

// goScope parses the arguments of go test/build/vet. It returns a reason when
// the arguments cannot be represented as a scope. Flags that stop the checks
// from running, and unknown flags, are kept in Filters so the scope is narrow
// and never matches a plain run.
func goScope(tool string, args []word, workdir string, env []string) (s Scope, reason string, jsonOutput bool) {
	s = Scope{Tool: "go " + tool, Workdir: workdir, Env: append([]string(nil), env...)}
	sort.Strings(s.Env)
	var flagWords []word
	for _, v := range env {
		// GOFLAGS holds space-separated -flag=value words that apply like
		// command-line flags.
		if value, ok := strings.CutPrefix(v, "GOFLAGS="); ok {
			for _, f := range strings.Fields(value) {
				if !strings.HasPrefix(f, "-") {
					return s, "GOFLAGS value not recognized", false
				}
				flagWords = append(flagWords, word{text: f})
			}
		}
	}
	flagWords = append(flagWords, args...)
	for i := 0; i < len(flagWords); i++ {
		a := flagWords[i]
		if a.expands {
			return s, "argument uses shell expansion", jsonOutput
		}
		if !strings.HasPrefix(a.text, "-") || a.text == "-" {
			s.Packages = append(s.Packages, cleanPattern(a.text))
			continue
		}
		name, value, hasValue := goFlag(a.text)
		switch name {
		case "-args":
			return s, "test binary arguments are not interpreted", jsonOutput
		case "-C":
			return s, "-C changes the working directory", jsonOutput
		}
		needsValue, filter := filterFlags[name]
		plain := false
		if !filter {
			needsValue, plain = plainFlags[name]
		}
		if !filter && !plain {
			s.Filters = append(s.Filters, a.text)
			if why, ok := noRunFlags[name]; ok && reason == "" {
				reason = why
			} else if reason == "" {
				reason = "flag " + quote(name) + " not recognized"
			}
			continue
		}
		if needsValue && !hasValue {
			if i+1 >= len(flagWords) || flagWords[i+1].expands {
				return s, "flag value missing or expanded", jsonOutput
			}
			i++
			value, hasValue = flagWords[i].text, true
		}
		if name == "-json" && value != "false" {
			if tool == "vet" && reason == "" {
				reason = "go vet -json reports findings with exit status 0"
			}
			jsonOutput = true
		}
		if filter {
			if hasValue {
				s.Filters = append(s.Filters, name+"="+value)
			} else {
				s.Filters = append(s.Filters, name)
			}
		}
	}
	if len(s.Packages) == 0 {
		s.Packages = []string{"."}
	}
	s.Packages = dedupe(s.Packages)
	sort.Strings(s.Filters)
	return s, reason, jsonOutput
}

func dedupe(values []string) []string {
	sort.Strings(values)
	out := values[:0]
	for i, v := range values {
		if i == 0 || v != values[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func cleanPattern(p string) string {
	if p != "." && p != ".." && !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../") {
		return p // An import path or file name, compared literally.
	}
	recursive := p == "./..." || strings.HasSuffix(p, "/...")
	base := path.Clean(strings.TrimSuffix(p, "/..."))
	if base != "." && base != ".." && !strings.HasPrefix(base, "../") {
		base = "./" + base
	}
	if recursive {
		if base == "." {
			return "./..."
		}
		return base + "/..."
	}
	return base
}

// goCheckText finds go test/build/vet anywhere in a command, including inside
// wrappers and quoted scripts. It decides only that a check is present.
var goCheckText = regexp.MustCompile(`(?:^|[\s;&|("'` + "`" + `])go\s+(test|build|vet)(?:$|[\s;&|)"'` + "`" + `])`)

// command is the classification of one shell command.
type command struct {
	check      bool
	strict     bool   // Outcome attributable to the check alone.
	reason     string // Why a recognized check is ambiguous.
	scope      Scope
	jsonOutput bool // go test -json prints events.
	mutator    string
	unknown    string
	readOnly   bool
	wrapperOf  string
}

func classify(cmd, baseDir string) command {
	p := lex(cmd)
	var c command
	segments, ops := p.segments, p.ops
	dir := baseDir
	cdPrefix := false
	if len(segments) >= 2 && len(ops) >= 1 && ops[0] == "&&" && isCD(segments[0]) {
		dir = resolve(baseDir, segments[0].words[1].text)
		cdPrefix = true
	}
	// Strict form: [cd DIR &&] [VAR=value ...] go test|build|vet ARGS [2>&1].
	if !p.invalid && !p.substitution && !p.subshell {
		var seg *segment
		switch {
		case cdPrefix && len(segments) == 2 && len(ops) == 1:
			seg = &segments[1]
		case !cdPrefix && len(segments) == 1 && len(ops) == 0:
			seg = &segments[0]
		}
		if seg != nil {
			env, words := splitAssignments(seg.words)
			if isGoCheck(words) {
				c.check = true
				c.scope, c.reason, c.jsonOutput = goScope(words[1].text, words[2:], dir, env)
				for _, r := range seg.redirects {
					if r.op != "2>&1" && c.reason == "" {
						c.reason = "output redirection"
					}
					if writesFile(r) {
						c.mutator = "output redirection"
					}
				}
				c.strict = c.reason == ""
				return c
			}
			if tool, args, ok := matchRunner(words); ok {
				c.check = true
				c.scope, c.reason = runnerScope(tool, args, dir, env)
				for _, r := range seg.redirects {
					if r.op != "2>&1" && c.reason == "" {
						c.reason = "output redirection"
					}
					if writesFile(r) {
						c.mutator = "output redirection"
					}
				}
				c.strict = c.reason == ""
				return c
			}
		}
	}
	checkIndex := -1
	for i, seg := range segments {
		if i == 0 && cdPrefix {
			continue
		}
		env, words := splitAssignments(seg.words)
		if isGoCheck(words) {
			c.check, checkIndex = true, i
			c.scope, _, _ = goScope(words[1].text, words[2:], dir, env)
			break
		}
		if tool, args, ok := matchRunner(words); ok {
			c.check, checkIndex = true, i
			c.scope, _ = runnerScope(tool, args, dir, env)
			break
		}
		if name := wrapper(words); name != "" {
			c.check, checkIndex, c.wrapperOf = true, i, name
			c.scope = Scope{Tool: name, Workdir: dir, Command: strings.Join(texts(words), " ")}
			if goCheckText.MatchString(cmd) {
				c.scope.Tool = "go " + goCheckText.FindStringSubmatch(cmd)[1]
			} else if tool := runnerMentionTool(cmd); tool != "" {
				c.scope.Tool = tool
			}
			break
		}
	}
	if !c.check && goCheckText.MatchString(cmd) {
		c.check = true
		c.scope = Scope{Tool: "go " + goCheckText.FindStringSubmatch(cmd)[1], Workdir: dir, Command: strings.TrimSpace(cmd)}
		for i, seg := range segments {
			if goCheckText.MatchString(strings.Join(texts(seg.words), " ")) {
				checkIndex = i
				break
			}
		}
	} else if !c.check && runnerCheckText.MatchString(cmd) {
		tool := runnerMentionTool(cmd)
		if tool == "" {
			tool = "check"
		}
		c.check = true
		c.scope = Scope{Tool: tool, Workdir: dir, Command: strings.TrimSpace(cmd)}
		for i, seg := range segments {
			if runnerCheckText.MatchString(strings.Join(texts(seg.words), " ")) {
				checkIndex = i
				break
			}
		}
	}
	if c.check {
		c.reason = ambiguity(p, ops, cdPrefix, c.wrapperOf)
	}
	// Classify the remaining segments for possible edits.
	if p.invalid || p.substitution || p.subshell {
		if !c.check {
			c.unknown = "command not tokenized conservatively"
		}
		return c
	}
	for i, seg := range segments {
		if i == checkIndex || i == 0 && cdPrefix {
			continue
		}
		for _, r := range seg.redirects {
			if writesFile(r) {
				c.mutator = "output redirection"
			}
		}
		kind, detail := segmentKind(seg)
		switch kind {
		case "mutator":
			if c.mutator == "" {
				c.mutator = detail
			}
		case "unknown":
			if c.unknown == "" {
				c.unknown = detail
			}
		}
	}
	c.readOnly = !c.check && c.mutator == "" && c.unknown == ""
	return c
}

func hasFilter(s Scope, name string) bool {
	for _, f := range s.Filters {
		if f == name || strings.HasPrefix(f, name+"=") {
			return true
		}
	}
	return false
}

func isCD(seg segment) bool {
	return len(seg.words) == 2 && seg.words[0].text == "cd" && !seg.words[1].expands && seg.words[1].text != "-" && len(seg.redirects) == 0
}

func isGoCheck(words []word) bool {
	return len(words) >= 2 && words[0].text == "go" && (words[1].text == "test" || words[1].text == "build" || words[1].text == "vet")
}

// wrapper names a command that may run checks whose scope and outcome are
// hidden: make targets, npm test and scripts named like a test runner.
func wrapper(words []word) string {
	if len(words) == 0 {
		return ""
	}
	head := words[0].text
	switch head {
	case "bash", "sh", "zsh", "timeout", "env", "xargs", "nohup", "time", "watch":
		return ""
	case "make", "gmake":
		targets := 0
		for _, w := range words[1:] {
			if strings.HasPrefix(w.text, "-") || strings.Contains(w.text, "=") {
				continue
			}
			targets++
			if testLike(w.text) || w.text == "build" || w.text == "vet" || w.text == "lint" {
				return "make"
			}
		}
		if targets == 0 {
			return "make"
		}
	case "npm", "pnpm", "yarn":
		if len(words) > 1 && (words[1].text == "test" || words[1].text == "t" || words[1].text == "run" && len(words) > 2 && testLike(words[2].text)) {
			return head
		}
	}
	if strings.Contains(head, "/") && testLike(path.Base(head)) {
		return "script"
	}
	return ""
}

func testLike(name string) bool {
	for _, part := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r < 'a' || r > 'z' }) {
		switch part {
		case "test", "tests", "check", "ci":
			return true
		}
	}
	return false
}

func ambiguity(p lexed, ops []string, cdPrefix bool, wrapperOf string) string {
	switch {
	case p.invalid:
		return "command not tokenized conservatively"
	case p.substitution:
		return "command substitution"
	case p.subshell:
		return "subshell"
	}
	for i, op := range ops {
		switch op {
		case "|":
			return "pipeline; the recorded status belongs to the last command"
		case "||":
			return "|| fallback can mask the status"
		case ";":
			return "; sequence; the recorded status belongs to the last command"
		case "&":
			return "background job"
		case "&&":
			if i > 0 || !cdPrefix {
				return "&& chain"
			}
		}
	}
	if wrapperOf != "" {
		return "wrapped by " + wrapperOf + "; scope and outcome hidden"
	}
	return "wrapped command; scope and outcome hidden"
}

func writesFile(r redirect) bool {
	if !strings.Contains(r.op, ">") || strings.Contains(r.op, ">&") {
		return false
	}
	return r.target != "/dev/null"
}

// sedPrint matches sed print scripts such as 1,20p, $p and /re/p, joined by ;.
var sedPrint = regexp.MustCompile(`^(?:(?:\d+|\$|/[^/]*/)(?:,(?:\d+|\$|/[^/]*/))?p;?)+$`)

// segmentKind applies the documented read-only allowlist and mutator list.
func segmentKind(seg segment) (string, string) {
	_, words := splitAssignments(seg.words)
	if len(words) == 0 {
		return "unknown", "assignment only"
	}
	args := texts(words)
	head := args[0]
	switch head {
	case "rg":
		for _, a := range args[1:] {
			if a == "--pre" || strings.HasPrefix(a, "--pre=") || a == "--pre-glob" || strings.HasPrefix(a, "--pre-glob=") {
				return "unknown", "rg --pre"
			}
		}
		return "read", ""
	case "cd", "ls", "cat", "grep", "head", "tail", "wc", "pwd", "echo", "true":
		return "read", ""
	case "git":
		if len(args) > 1 {
			switch args[1] {
			case "status", "diff", "log", "show":
				for _, a := range args[2:] {
					if a == "--output" || strings.HasPrefix(a, "--output=") || a == "--ext-diff" {
						return "unknown", "git " + args[1] + " " + a
					}
				}
				return "read", ""
			case "checkout", "restore", "reset", "stash", "apply", "switch", "clean", "rm", "mv":
				return "mutator", "git " + args[1]
			}
		}
	case "sed":
		quiet, expressions := false, false
		var scripts []string
		for i := 1; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "--in-place" || strings.HasPrefix(a, "--in-place=") || strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "i"):
				return "mutator", "sed -i"
			case a == "-n" || a == "--quiet" || a == "--silent":
				quiet = true
			case a == "-e" && i+1 < len(args):
				i++
				scripts, expressions = append(scripts, args[i]), true
			case strings.HasPrefix(a, "--expression="):
				scripts, expressions = append(scripts, strings.TrimPrefix(a, "--expression=")), true
			case strings.HasPrefix(a, "-"):
				return "unknown", "sed " + a
			case !expressions && len(scripts) == 0:
				scripts = append(scripts, a)
			}
		}
		// Only print scripts are read-only; w, W, e and s///w can write
		// files or run commands.
		for _, script := range scripts {
			if !sedPrint.MatchString(script) {
				return "unknown", "sed script not on the read-only allowlist"
			}
		}
		if quiet && len(scripts) > 0 {
			return "read", ""
		}
	case "perl":
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "i") {
				return "mutator", "perl -i"
			}
		}
	case "find":
		for _, a := range args[1:] {
			switch a {
			case "-delete":
				return "mutator", "find -delete"
			case "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return "unknown", "find " + a
			}
		}
		return "read", ""
	case "tee", "mv", "cp", "rm", "apply_patch":
		return "mutator", head
	case "gofmt":
		for _, a := range args[1:] {
			if a == "-w" || strings.HasPrefix(a, "-w=") {
				return "mutator", "gofmt -w"
			}
		}
	case "go":
		if len(args) > 1 && args[1] == "generate" {
			return "mutator", "go generate"
		}
		if len(args) > 2 && args[1] == "mod" && args[2] == "tidy" {
			return "mutator", "go mod tidy"
		}
	}
	return "unknown", head
}
