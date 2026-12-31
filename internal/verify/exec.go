package verify

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A Codex exec call runs a JavaScript script that calls tools as
// tools.<name>(...). This file reads those calls with a small, conservative
// scanner; it is not a JavaScript engine. A call is interpreted only when it is
// a plain top-level statement whose argument is a literal. Everything else is
// dynamic and reported as a gap. A script the scanner cannot tokenize, or that
// uses the tools object in any other way, is not interpreted at all.

type jsTok struct {
	kind    byte   // 'i' identifier or keyword, 'n' number, 's' string, 'r' regular expression, 'p' punctuator
	text    string // Source text of identifiers, numbers and punctuators.
	value   string // Decoded value of a string or template literal.
	dynamic bool   // Template literal with ${...}, or an escape that was not decoded.
	depth   int    // Nesting of (), [], {} and ${} around the token.
	braces  int    // How many of those are {} or ${}: blocks, bodies, objects or substitutions.
	tmpl    bool   // Template literal.
	line    int    // Line number, for automatic semicolon insertion.
	pos     int    // Byte offsets of the token in the source.
	end     int
}

var jsPunctuators = []string{">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=", "=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "**", "<<", ">>"}

// Keywords after which a slash starts a regular expression, not a division.
var jsExpressionKeywords = map[string]bool{"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true, "void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true, "await": true}

func isIdentByte(c byte, first bool) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || !first && c >= '0' && c <= '9'
}

// isIdentRune reports whether a non-ASCII rune can be part of a JavaScript
// identifier: a letter, or after the first rune a combining mark, digit,
// connector, ZWNJ or ZWJ.
func isIdentRune(r rune, first bool) bool {
	return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || !first && (unicode.In(r, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc) || r == 0x200C || r == 0x200D)
}

// jsLineBreaks counts line terminators: LF, CR not followed by LF, U+2028 and
// U+2029.
func jsLineBreaks(s string) int {
	n := strings.Count(s, "\n") + strings.Count(s, "\u2028") + strings.Count(s, "\u2029")
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' && (i+1 == len(s) || s[i+1] != '\n') {
			n++
		}
	}
	return n
}

// lineCommentEnd returns the offset of the line terminator that ends a line
// comment, or len(s).
func lineCommentEnd(s string) int {
	if j := strings.IndexAny(s, "\n\r\u2028\u2029"); j >= 0 {
		return j
	}
	return len(s)
}

// identEnd returns the end of the identifier that starts at s[0].
func identEnd(s string) int {
	j := 0
	for j < len(s) {
		if c := s[j]; c < utf8.RuneSelf {
			if !isIdentByte(c, j == 0) {
				break
			}
			j++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[j:])
		if r == utf8.RuneError || !isIdentRune(r, j == 0) {
			break
		}
		j += size
	}
	return j
}

// Characters that lex differently inside a regular expression and outside it.
const regexAmbiguous = "'\"`/\\()[]{}"

// lexJS tokenizes a script. It fails on anything it cannot represent:
// unterminated literals or comments, unbalanced brackets, escapes outside strings, private names, decorators,
// non-ASCII characters that are neither identifier parts nor whitespace, and
// a slash after ")" or "}" that could start a regular expression whose text
// would lex differently as code.
func lexJS(src string) ([]jsTok, bool) {
	var toks []jsTok
	type frame struct {
		open byte // '(', '[', '{', or '$' for a template substitution.
		tmpl int  // Template token index for '$'.
	}
	var stack []frame
	braces := func() int {
		n := 0
		for _, f := range stack {
			if f.open == '{' || f.open == '$' {
				n++
			}
		}
		return n
	}
	line := 0
	i := 0
	// template scans template text from i. It returns true at the closing
	// backtick and false at a substitution, or fails.
	template := func(t int) (closed, ok bool) {
		var b strings.Builder
		defer func() { toks[t].value += b.String() }()
		for i < len(src) {
			switch c := src[i]; {
			case c == '`':
				i++
				return true, true
			case c == '\\':
				v, n, decoded := jsEscape(src[i:])
				if n == 0 {
					return false, false
				}
				if !decoded {
					toks[t].dynamic = true
				}
				line += strings.Count(src[i:i+n], "\n")
				b.WriteString(v)
				i += n
			case c == '$' && i+1 < len(src) && src[i+1] == '{':
				toks[t].dynamic = true
				stack = append(stack, frame{'$', t})
				i += 2
				return false, true
			case c == '\r':
				// Template literals normalize CR and CRLF to LF.
				b.WriteByte('\n')
				line++
				i++
				if i < len(src) && src[i] == '\n' {
					i++
				}
			default:
				if c == '\n' {
					line++
				}
				b.WriteByte(c)
				i++
			}
		}
		return false, false
	}
	for i < len(src) {
		if len(toks) >= 8192 || len(stack) > 64 {
			return nil, false
		}
		c := src[i]
		start := i
		depth, nb := len(stack), braces()
		if c >= utf8.RuneSelf {
			// Outside literals, a non-ASCII character is whitespace, a line
			// terminator or part of an identifier. Anything else fails.
			r, size := utf8.DecodeRuneInString(src[i:])
			switch {
			case r == 0x2028 || r == 0x2029:
				line++
				i += size
				continue
			case r == 0xFEFF || unicode.IsSpace(r):
				i += size
				continue
			case r == utf8.RuneError || !isIdentRune(r, true):
				return nil, false
			}
		}
		switch {
		case c == '\n':
			line++
			i++
			continue
		case c == '\r':
			if i+1 == len(src) || src[i+1] != '\n' {
				line++
			}
			i++
			continue
		case c == ' ' || c == '\t' || c == '\f' || c == '\v':
			i++
			continue
		case strings.HasPrefix(src[i:], "//"):
			// A line comment ends at any line terminator, including CR,
			// U+2028 and U+2029.
			i += lineCommentEnd(src[i:])
			continue
		case strings.HasPrefix(src[i:], "/*"):
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				return nil, false
			}
			line += jsLineBreaks(src[i : i+2+j])
			i += j + 4
			continue
		case c == '\'' || c == '"':
			v, n, dynamic, ok := jsString(src[i:], c)
			if !ok {
				return nil, false
			}
			toks = append(toks, jsTok{kind: 's', value: v, dynamic: dynamic, depth: depth, braces: nb, line: line, pos: start, end: start + n})
			line += jsLineBreaks(src[i : i+n])
			i += n
			continue
		case c == '`':
			toks = append(toks, jsTok{kind: 's', tmpl: true, depth: depth, braces: nb, line: line, pos: start})
			t := len(toks) - 1
			i++
			closed, ok := template(t)
			if !ok {
				return nil, false
			}
			if closed {
				toks[t].end = i
			}
			continue
		case c == '}' && len(stack) > 0 && stack[len(stack)-1].open == '$':
			t := stack[len(stack)-1].tmpl
			stack = stack[:len(stack)-1]
			i++
			closed, ok := template(t)
			if !ok {
				return nil, false
			}
			if closed {
				toks[t].end = i
			}
			continue
		case isIdentByte(c, true) || c >= utf8.RuneSelf:
			j := i + identEnd(src[i:])
			toks = append(toks, jsTok{kind: 'i', text: src[i:j], depth: depth, braces: nb, line: line, pos: start, end: j})
			i = j
			continue
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			j := i + 1
			for j < len(src) && (isIdentByte(src[j], false) || src[j] == '.' || (src[j] == '+' || src[j] == '-') && (src[j-1] == 'e' || src[j-1] == 'E') && !strings.HasPrefix(src[i:], "0x") && !strings.HasPrefix(src[i:], "0X")) {
				j++
			}
			toks = append(toks, jsTok{kind: 'n', text: src[i:j], depth: depth, braces: nb, line: line, pos: start, end: j})
			i = j
			continue
		case c == '/':
			// After ")" or "}" a slash is a division after an expression, but
			// starts a regular expression after a block or an if, for, while
			// or with head. Neither is decided here: when the text up to a
			// possible closing slash would lex differently as code, the script
			// is not tokenized. After "]", "++" and "--" it is a division.
			regex, ambiguous := len(toks) == 0, false
			if n := len(toks); n > 0 {
				prev := toks[n-1]
				ambiguous = prev.kind == 'p' && (prev.text == ")" || prev.text == "}")
				regex = prev.kind == 'p' && !ambiguous && prev.text != "]" && prev.text != "++" && prev.text != "--" || prev.kind == 'i' && jsExpressionKeywords[prev.text]
			}
			if ambiguous {
				if body, ok := regexBody(src[i:]); ok && strings.ContainsAny(body, regexAmbiguous) {
					return nil, false
				}
			}
			if regex {
				j, class := i+1, false
				for ; j < len(src); j++ {
					if src[j] == '\n' || src[j] == '\r' || strings.HasPrefix(src[j:], "\u2028") || strings.HasPrefix(src[j:], "\u2029") {
						return nil, false
					}
					if src[j] == '\\' {
						j++
						continue
					}
					if src[j] == '[' {
						class = true
					} else if src[j] == ']' {
						class = false
					} else if src[j] == '/' && !class {
						break
					}
				}
				if j >= len(src) {
					return nil, false
				}
				j++
				for j < len(src) && isIdentByte(src[j], false) {
					j++
				}
				toks = append(toks, jsTok{kind: 'r', depth: depth, braces: nb, line: line, pos: start, end: j})
				i = j
				continue
			}
		}
		text := ""
		for _, p := range jsPunctuators {
			if strings.HasPrefix(src[i:], p) {
				text = p
				break
			}
		}
		if text == "" {
			if !strings.ContainsRune("()[]{};,<>+-*/%&|^!~?:=.@#", rune(c)) || c == '@' || c == '#' {
				return nil, false
			}
			text = string(c)
		}
		switch text {
		case "(", "[", "{":
			stack = append(stack, frame{open: text[0]})
		case ")", "]", "}":
			want := map[string]byte{")": '(', "]": '[', "}": '{'}[text]
			if len(stack) == 0 || stack[len(stack)-1].open != want {
				return nil, false
			}
			stack = stack[:len(stack)-1]
			depth, nb = len(stack), braces()
		}
		toks = append(toks, jsTok{kind: 'p', text: text, depth: depth, braces: nb, line: line, pos: start, end: i + len(text)})
		i += len(text)
	}
	if len(stack) != 0 {
		return nil, false
	}
	return toks, true
}

// regexBody returns the text between s[0] == '/' and the slash that would
// close a regular expression starting there, on the same line.
func regexBody(s string) (string, bool) {
	class := false
	for j := 1; j < len(s); j++ {
		switch {
		case s[j] == '\n' || s[j] == '\r' || strings.HasPrefix(s[j:], "\u2028") || strings.HasPrefix(s[j:], "\u2029"):
			return "", false
		case s[j] == '\\':
			j++
		case s[j] == '[':
			class = true
		case s[j] == ']':
			class = false
		case s[j] == '/' && !class:
			return s[1:j], true
		}
	}
	return "", false
}

// jsString decodes a quoted string literal. An escape it does not decode
// marks the value dynamic.
func jsString(s string, quote byte) (value string, n int, dynamic, ok bool) {
	var b strings.Builder
	for i := 1; i < len(s); {
		switch c := s[i]; {
		case c == quote:
			return b.String(), i + 1, dynamic, true
		case c == '\n' || c == '\r':
			return "", 0, false, false
		case c == '\\':
			v, n, decoded := jsEscape(s[i:])
			if n == 0 {
				return "", 0, false, false
			}
			dynamic = dynamic || !decoded
			b.WriteString(v)
			i += n
		default:
			b.WriteByte(c)
			i++
		}
	}
	return "", 0, false, false
}

func hexValue(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	return int(v), err == nil
}

// jsEscape decodes one escape sequence at s[0] == '\\'. It returns the
// consumed length (0 when the source ends) and whether the value was decoded.
func jsEscape(s string) (value string, n int, decoded bool) {
	if len(s) < 2 {
		return "", 0, false
	}
	switch c := s[1]; c {
	case 'n':
		return "\n", 2, true
	case 't':
		return "\t", 2, true
	case 'r':
		return "\r", 2, true
	case 'b':
		return "\b", 2, true
	case 'f':
		return "\f", 2, true
	case 'v':
		return "\v", 2, true
	case '\n':
		return "", 2, true // Line continuation.
	case '\r':
		if len(s) > 2 && s[2] == '\n' {
			return "", 3, true
		}
		return "", 2, true
	case '0':
		if len(s) > 2 && s[2] >= '0' && s[2] <= '9' {
			return "", 2, false // Legacy octal escape.
		}
		return "\x00", 2, true
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return "", 2, false
	case 'x':
		if len(s) < 4 {
			return "", len(s), false
		}
		v, ok := hexValue(s[2:4])
		if !ok {
			return "", 2, false
		}
		return string(rune(v)), 4, true
	case 'u':
		v, n, ok := unicodeEscape(s)
		if !ok {
			return "", max(n, 2), false
		}
		if utf16.IsSurrogate(rune(v)) {
			// A surrogate pair is two escapes; a lone surrogate is not decoded.
			if lo, m, ok := unicodeEscape(s[n:]); ok && strings.HasPrefix(s[n:], `\u`) {
				if r := utf16.DecodeRune(rune(v), rune(lo)); r != utf8.RuneError {
					return string(r), n + m, true
				}
			}
			return "", n, false
		}
		return string(rune(v)), n, true
	}
	r, size := utf8.DecodeRuneInString(s[1:])
	if r == ' ' || r == ' ' {
		return "", 1 + size, true // Line continuation.
	}
	return s[1 : 1+size], 1 + size, true // Identity escape, including \' \" \\ \` \$.
}

func unicodeEscape(s string) (int, int, bool) {
	if len(s) < 2 || s[0] != '\\' || s[1] != 'u' {
		return 0, 0, false
	}
	if len(s) > 2 && s[2] == '{' {
		j := strings.IndexByte(s, '}')
		if j < 0 {
			return 0, 2, false
		}
		v, ok := hexValue(s[3:j])
		if !ok || v > 0x10FFFF {
			return 0, j + 1, false
		}
		return v, j + 1, true
	}
	if len(s) < 6 {
		return 0, 2, false
	}
	v, ok := hexValue(s[2:6])
	if !ok || strings.ContainsAny(s[2:6], "+-") {
		return 0, 2, false
	}
	return v, 6, true
}

// Script analysis.

type execCall struct {
	name     string
	argument string // Raw argument source, for check detection in dynamic calls.
	str      *jsTok // Literal string argument.
	object   map[string]jsTok
	literal  bool // The argument is a literal string or a literal object.
	// Unconditional: the call is in a top-level statement before any
	// top-level control flow, outside any block, function body, object or
	// substitution, and its statement has no conditional operator or function.
	unconditional bool
	awaited       bool // Directly preceded by await.
	direct        bool // The script prints the call's result unchanged.
	printedBy     int  // Token index of the text statement that prints it.
}

type execScript struct {
	calls     []execCall
	opaque    string // Why the script is not interpreted at all.
	runtime   string // An identifier that can reach tools or files outside the scanned calls.
	straight  bool   // Every call is unconditional, awaited and alone in its statement: textual order is run order.
	failMarks bool   // A string literal in the script contains FAIL.
	// Positional: the script is straight-line and calls text only in plain
	// top-level text(...) statements, so the i-th printed block was written by
	// the i-th of them.
	positional bool
	texts      []int // Token indexes of the text statements.
	// An identifier names apply_patch other than as a scanned
	// tools.apply_patch call: a call the scanner may not see.
	unscannedPatch bool
}

// Statements after one of these at the top level may not run, or may run
// repeatedly, so later calls are dynamic.
var jsControl = map[string]bool{"if": true, "else": true, "for": true, "while": true, "do": true, "switch": true, "case": true, "try": true, "catch": true, "finally": true, "return": true, "throw": true, "break": true, "continue": true, "with": true, "yield": true}

// Identifiers that can call tools, edit files or defer work outside the
// scanned calls.
var jsRuntime = map[string]bool{"eval": true, "Function": true, "require": true, "import": true, "globalThis": true, "process": true, "Deno": true, "Bun": true, "window": true, "self": true, "this": true, "Reflect": true, "Proxy": true, "setTimeout": true, "setInterval": true, "setImmediate": true, "queueMicrotask": true}

// Tokens that make the rest of their statement conditional, or define code
// that runs later.
var jsConditional = map[string]bool{"?": true, "?.": true, "&&": true, "||": true, "??": true, "&&=": true, "||=": true, "??=": true, "=>": true, "function": true, "class": true}

func parseExec(src string) execScript {
	toks, ok := lexJS(src)
	if !ok {
		return execScript{opaque: detailNotTokenized}
	}
	s := execScript{straight: true}
	property := func(k int) bool { return k > 0 && (toks[k-1].text == "." || toks[k-1].text == "?.") }
	control := len(toks) // First top-level control keyword.
	for k, t := range toks {
		if t.kind == 'i' && t.depth == 0 && jsControl[t.text] && !property(k) && control == len(toks) {
			control = k
		}
		if t.kind == 'i' && jsRuntime[t.text] && !property(k) && s.runtime == "" {
			s.runtime = t.text
		}
		if t.kind == 's' && strings.Contains(t.value, "FAIL") {
			s.failMarks = true
		}
		if t.kind == 'i' && t.text == "Promise" {
			s.straight = false
		}
	}
	if s.runtime != "" {
		s.straight = false
	}
	start, end := statements(toks)
	conditional := map[int]bool{} // Statement start to whether it is conditional.
	calls := map[int]int{}        // Statement start to its number of calls.
	for k, t := range toks {
		if (t.kind == 'p' || t.kind == 'i' && !property(k)) && (jsConditional[t.text] || t.kind == 'i' && jsControl[t.text]) {
			conditional[start[k]] = true
		}
	}
	for k := 0; k < len(toks); k++ {
		t := toks[k]
		if t.kind != 'i' || t.text != "tools" || property(k) {
			continue
		}
		if k+3 >= len(toks) || toks[k+1].text != "." || toks[k+2].kind != 'i' || toks[k+3].text != "(" {
			return execScript{opaque: detailToolsObject}
		}
		closing := matching(toks, k+3)
		if closing < 0 {
			return execScript{opaque: detailNotTokenized}
		}
		call := execCall{name: toks[k+2].text, argument: src[toks[k+3].end:toks[closing].pos]}
		call.str, call.object, call.literal = literalArgument(toks[k+4 : closing])
		call.unconditional = t.braces == 0 && start[k] < control && !conditional[start[k]]
		call.awaited = k > 0 && toks[k-1].kind == 'i' && toks[k-1].text == "await"
		call.printedBy = -1
		if call.unconditional {
			call.printedBy = printsDirectly(toks, k, closing, start, end)
		}
		call.direct = call.printedBy >= 0
		calls[start[k]]++
		s.calls = append(s.calls, call)
	}
	for _, call := range s.calls {
		if !call.unconditional || !call.awaited {
			s.straight = false
		}
	}
	for _, n := range calls {
		if n > 1 {
			s.straight = false
		}
	}
	s.positional = s.straight
	for k, t := range toks {
		if t.kind == 'i' && strings.Contains(t.text, "apply_patch") && !(k >= 2 && toks[k-1].text == "." && toks[k-2].text == "tools" && !property(k-2)) {
			s.unscannedPatch = true
		}
		if t.kind != 'i' {
			continue
		}
		if property(k) {
			if t.text == "text" && k+1 < len(toks) && toks[k+1].text == "(" {
				s.positional = false // A method named text may write blocks too.
			}
			continue
		}
		switch t.text {
		case "console", "image", "print", "display":
			s.positional = false // Other ways to write output blocks.
		case "text":
			closing := -1
			if k+1 < len(toks) && toks[k+1].text == "(" {
				closing = matching(toks, k+1)
			}
			if closing < 0 || start[k] != k || k >= control || t.braces != 0 || !(end[k] == closing || end[k] == closing+1 && toks[closing+1].text == ";") {
				s.positional = false
			}
			s.texts = append(s.texts, k)
		}
	}
	return s
}

// statements splits the script into top-level statements at semicolons and at
// line breaks where automatic semicolon insertion applies. Where that is not
// certain, statements are merged, which only makes more calls conditional.
func statements(toks []jsTok) (start, end []int) {
	start, end = make([]int, len(toks)), make([]int, len(toks))
	s := 0
	cut := func(e int) {
		for m := s; m <= e; m++ {
			start[m], end[m] = s, e
		}
		s = e + 1
	}
	for m, t := range toks {
		if t.depth != 0 {
			continue
		}
		if t.kind == 'p' && t.text == ";" {
			cut(m)
			continue
		}
		if m+1 < len(toks) && toks[m+1].depth == 0 && toks[m+1].line > t.line && endsExpression(t) && startsStatement(toks[m+1]) {
			cut(m)
		}
	}
	if s < len(toks) {
		cut(len(toks) - 1)
	}
	return start, end
}

func declaration(t jsTok) bool {
	return t.kind == 'i' && (t.text == "const" || t.text == "let" || t.text == "var")
}

func endsExpression(t jsTok) bool {
	switch t.kind {
	case 'n', 's', 'r':
		return true
	case 'i':
		return !jsExpressionKeywords[t.text] && !declaration(t)
	}
	return t.text == ")" || t.text == "]" || t.text == "}"
}

// A string, bracket or operator on the next line can continue the
// expression, so only a name, number or quoted string starts a statement.
func startsStatement(t jsTok) bool {
	return t.kind == 'i' && t.text != "in" && t.text != "instanceof" && t.text != "of" || t.kind == 'n' || t.kind == 's' && !t.tmpl
}

// printsDirectly reports whether the call's statement prints its result
// unchanged, as one of:
//
//	text([await] tools.x(...))
//	const|let|var V = [await] tools.x(...)   with a later text(V) or text(JSON.stringify(V))
//	V = [await] tools.x(...)                 likewise
func printsDirectly(toks []jsTok, k, closing int, start, end []int) int {
	a := k
	if a > 0 && toks[a-1].text == "await" {
		a--
	}
	stmtEnd := func(e int) bool {
		return end[k] == e || end[k] == e+1 && toks[e+1].text == ";"
	}
	switch {
	case a >= 2 && toks[a-1].text == "(" && toks[a-2].text == "text" && start[k] == a-2 && !(a >= 3 && (toks[a-3].text == "." || toks[a-3].text == "?.")):
		if closing+1 < len(toks) && toks[closing+1].text == ")" && toks[closing+1].depth == 0 && stmtEnd(closing+1) {
			return a - 2
		}
		return -1
	case a >= 2 && toks[a-1].text == "=" && toks[a-2].kind == 'i' && stmtEnd(closing):
		v := a - 2
		if start[k] != v && !(v >= 1 && start[k] == v-1 && declaration(toks[v-1])) {
			return -1
		}
		return printsUnchanged(toks, toks[v].text, v, closing)
	}
	return -1
}

func matching(toks []jsTok, open int) int {
	for j := open + 1; j < len(toks); j++ {
		if toks[j].depth == toks[open].depth && toks[j].kind == 'p' && (toks[j].text == ")" || toks[j].text == "]" || toks[j].text == "}") {
			return j
		}
	}
	return -1
}

// literalArgument accepts one string literal without substitutions, or one
// object literal whose keys are names or strings and whose values are
// literals or arrays of literals.
func literalArgument(args []jsTok) (*jsTok, map[string]jsTok, bool) {
	if n := len(args); n > 0 && args[n-1].text == "," {
		args = args[:n-1]
	}
	if len(args) == 1 && args[0].kind == 's' && !args[0].dynamic {
		return &args[0], nil, true
	}
	if len(args) < 2 || args[0].text != "{" || args[len(args)-1].text != "}" {
		return nil, nil, false
	}
	object := map[string]jsTok{}
	body := args[1 : len(args)-1]
	for i := 0; i < len(body); {
		key := body[i]
		if key.kind != 'i' && key.kind != 's' && key.kind != 'n' || key.dynamic || i+2 >= len(body) || body[i+1].text != ":" {
			return nil, nil, false
		}
		name := key.text
		if key.kind == 's' {
			name = key.value
		}
		j := i + 2
		value := body[j]
		switch {
		case value.kind == 's' && !value.dynamic, value.kind == 'n', value.kind == 'i' && (value.text == "true" || value.text == "false" || value.text == "null"):
			j++
		case value.text == "-" && j+1 < len(body) && body[j+1].kind == 'n':
			j += 2
		case value.text == "[":
			end := matching(body, j)
			if end < 0 {
				return nil, nil, false
			}
			for _, item := range body[j+1 : end] {
				if !(item.kind == 's' && !item.dynamic || item.kind == 'n' || item.text == ",") {
					return nil, nil, false
				}
			}
			value = jsTok{kind: 'a'}
			j = end + 1
		default:
			return nil, nil, false
		}
		object[name] = value
		if j < len(body) && body[j].text != "," {
			return nil, nil, false
		}
		i = j + 1
	}
	return nil, object, true
}

// printsUnchanged reports whether the variable assigned at toks[target] is
// printed as text(v), text(JSON.stringify(v)) or
// text(JSON.stringify(v, null, <number>)) after the call, and is otherwise only
// read through property access. Any other use, a spread, or a write to the
// variable or its properties (an assignment, ++, --, delete, or an assignment
// or for-in/of target) makes the printed value indirect.
func printsUnchanged(toks []jsTok, v string, target, callEnd int) int {
	printed := -1
	next := func(m int) string {
		if m >= 0 && m < len(toks) {
			return toks[m].text
		}
		return ""
	}
	// A plain text(...) statement callee: not a method, at the top level.
	textCall := func(m int) bool {
		return m >= 0 && toks[m].kind == 'i' && toks[m].text == "text" && toks[m].depth == 0 && next(m-1) != "." && next(m-1) != "?."
	}
	for j, t := range toks {
		if t.kind == 'p' && t.text == "..." {
			return -1
		}
		if t.kind != 'i' || t.text != v || j == target || j > 0 && (toks[j-1].text == "." || toks[j-1].text == "?.") {
			continue
		}
		if j < callEnd {
			return -1
		}
		if p := next(j - 1); p == "++" || p == "--" || p == "delete" {
			return -1
		}
		stringified := j >= 6 && next(j-1) == "(" && next(j-2) == "stringify" && next(j-3) == "." && next(j-4) == "JSON" && next(j-5) == "(" && textCall(j-6) && next(j-7) != "." && next(j-7) != "?."
		switch {
		case j >= 2 && next(j-1) == "(" && textCall(j-2) && next(j+1) == ")":
			if printed < 0 {
				printed = j - 2
			}
		case stringified && next(j+1) == ")" && next(j+2) == ")",
			stringified && next(j+1) == "," && next(j+2) == "null" && next(j+3) == "," && j+4 < len(toks) && toks[j+4].kind == 'n' && next(j+5) == ")" && next(j+6) == ")":
			if printed < 0 {
				printed = j - 6
			}
		case next(j+1) == "." || next(j+1) == "?.":
			m := j + 1
			for (next(m) == "." || next(m) == "?.") && m+1 < len(toks) && toks[m+1].kind == 'i' {
				m += 2
			}
			// The printed fields are primitives: only a property write or a
			// computed member can change them.
			if assignmentOp(next(m)) || next(m) == "[" || next(m) == "of" || next(m) == "in" || assignmentTarget(toks, j) {
				return -1
			}
		default:
			return -1
		}
	}
	return printed
}

// assignmentTarget reports whether toks[j] is inside brackets that are the
// target of an assignment, such as ({k: v.x} = o), [v.x] = a or (v.x) = 1, or
// of a for-in/of head.
func assignmentTarget(toks []jsTok, j int) bool {
	for m := j - 1; m >= 0; m-- {
		if toks[m].kind != 'p' || toks[m].text != "{" && toks[m].text != "[" && toks[m].text != "(" {
			continue
		}
		closing := matching(toks, m)
		if closing < 0 {
			return true
		}
		if closing < j {
			continue // A closed sibling, not around toks[j].
		}
		if closing+1 < len(toks) {
			if n := toks[closing+1].text; assignmentOp(n) || n == "of" || n == "in" {
				return true
			}
		}
	}
	return false
}

func assignmentOp(op string) bool {
	switch op {
	case "=", "+=", "-=", "*=", "/=", "%=", "**=", "<<=", ">>=", ">>>=", "&=", "|=", "^=", "&&=", "||=", "??=", "++", "--":
		return true
	}
	return false
}

// Exec results.

type execOutput struct {
	result  int    // Result event index, or -1.
	banner  string // completed, failed, running or unknown.
	printed []string
}

func (a *analysis) execResult(i int) execOutput {
	out := execOutput{result: -1, banner: "unknown"}
	j, ok := a.result[i]
	if !ok {
		return out
	}
	out.result = j
	content := a.events[j].Content
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var head string
	if json.Unmarshal([]byte(content), &blocks) == nil && len(blocks) > 0 {
		head = blocks[0].Text
		for _, b := range blocks[1:] {
			if b.Type == "text" || b.Type == "input_text" || b.Type == "output_text" {
				out.printed = append(out.printed, b.Text)
			}
		}
	} else {
		head = content
	}
	banner, rest, _ := strings.Cut(head, "\n")
	switch banner = strings.TrimSpace(banner); {
	case banner == "Script completed":
		out.banner = "completed"
	case banner == "Script failed" || banner == "Script terminated":
		out.banner = "failed"
	case strings.HasPrefix(banner, "Script running"):
		out.banner = "running"
	}
	// Values printed into the native envelope follow its Output: line.
	if _, printed, ok := strings.Cut(rest, "Output:\n"); ok && strings.TrimSpace(printed) != "" {
		out.printed = append([]string{printed}, out.printed...)
	}
	return out
}

// Tools inside exec that can neither edit files nor run checks.
var execInert = map[string]bool{"web__run": true, "clock__curr_time": true, "view_image": true, "update_plan": true, "get_goal": true, "goals__get_goal": true, "update_goal": true, "goals__update_goal": true, "create_goal": true, "goals__create_goal": true, "update_running_summary": true, "wait_agent": true, "list_agents": true, "close_agent": true}

// Tools inside exec that hand work to another agent.
var execDelegating = map[string]bool{"spawn_agent": true, "send_message": true, "followup_task": true, "send_input": true, "resume_agent": true}

var (
	mcpReadVerbs  = map[string]bool{"get": true, "list": true, "read": true, "search": true, "fetch": true, "find": true, "query": true, "view": true, "describe": true, "lookup": true, "show": true}
	mcpWriteVerbs = map[string]bool{"create": true, "update": true, "delete": true, "write": true, "edit": true, "set": true, "put": true, "post": true, "add": true, "remove": true, "send": true, "run": true, "exec": true, "execute": true, "apply": true, "move": true, "rename": true, "upload": true, "patch": true, "archive": true, "open": true, "attach": true, "pull": true, "push": true, "commit": true, "merge": true, "save": true, "sync": true, "install": true, "start": true, "stop": true, "kill": true, "submit": true, "insert": true, "modify": true, "replace": true, "change": true, "generate": true, "import": true, "export": true, "load": true, "invoke": true, "call": true, "trigger": true, "deploy": true, "publish": true, "clone": true, "checkout": true, "transition": true, "assign": true, "comment": true, "reply": true, "mark": true, "link": true, "close": true, "approve": true}
)

// execToolKind classifies a tool name called inside exec.
func execToolKind(name string) string {
	switch name {
	case "exec_command", "apply_patch", "write_stdin":
		return name
	}
	if strings.HasPrefix(name, "mcp__") {
		return mcpKind(name)
	}
	base := name
	if k := strings.LastIndex(name, "__"); k >= 0 {
		base = name[k+2:]
	}
	switch {
	case execInert[name] || execInert[base] || strings.HasSuffix(name, "update_running_summary"):
		return "inert"
	case execDelegating[base]:
		return "delegated"
	}
	return "unknown"
}

// mcpKind ignores MCP tools whose action name reads (get, list, search, ...)
// and contains no word that can write. Everything else is not interpreted.
func mcpKind(name string) string {
	action := name[strings.LastIndex(name, "__")+2:]
	if strings.HasSuffix(action, "update_running_summary") {
		return "inert"
	}
	var words []string
	var b strings.Builder
	for i, r := range action {
		if r == '_' || r == '-' || r >= 'A' && r <= 'Z' && i > 0 {
			if b.Len() > 0 {
				words = append(words, b.String())
				b.Reset()
			}
		}
		if r != '_' && r != '-' {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	if b.Len() > 0 {
		words = append(words, b.String())
	}
	read := false
	for _, w := range words {
		if mcpWriteVerbs[w] {
			return "unknown"
		}
		read = read || mcpReadVerbs[w]
	}
	if read {
		return "inert"
	}
	return "unknown"
}

// Reasons recorded for exec evidence. They describe what was recorded.
const (
	reasonExecNoExit       = "nested in exec; exit code not recorded"
	reasonExecRunning      = "exec script still running when recorded"
	reasonExecPrintedRun   = "still running when printed; exit code not recorded"
	reasonExecEnvelope     = "exec result envelope not recognized"
	reasonExecOpaqueCheck  = "nested in a Codex exec script that is not interpreted"
	reasonExecDynamicCheck = "nested in exec with a dynamic argument or control flow"
	reasonPatchCompleted   = "exec script completed; the nested apply_patch result is not recorded"
	reasonPatchFailed      = "exec script failed; which call failed is not recorded"
	reasonPatchDynamic     = "apply_patch argument is not a literal patch, or the call is not a plain top-level statement"
	reasonPatchOpaque      = "exec script that is not interpreted mentions apply_patch"
	reasonExecFailLine     = "printed output shows a go failure line; exit code not recorded"
	reasonExecPrintedFail  = "printed exit code 0, but the printed output shows a go failure line"
	reasonPatchRuntime     = "exec script uses a runtime API and mentions apply_patch"
	reasonPatchUnscanned   = "apply_patch is named other than as a scanned tools.apply_patch call"
)

// Gap details for exec scripts.
const (
	detailNotTokenized   = "script not tokenized conservatively"
	detailToolsObject    = "the tools object is used other than as tools.<name>(...)"
	detailRuntime        = "script uses %s; calls through it are not interpreted"
	detailDynamicCommand = "exec_command with a dynamic argument or control flow"
	detailUnknownTool    = "exec tool %s not interpreted"
	detailWriteStdin     = "write_stdin to a running process, in exec"
	detailInExec         = "%s, in exec"
	detailMentioned      = "%s, named in exec text that is not interpreted"
)

var execReasons = []string{reasonExecNoExit, reasonExecRunning, reasonExecPrintedRun, reasonExecEnvelope, reasonExecOpaqueCheck, reasonExecDynamicCheck, reasonPatchCompleted, reasonPatchFailed, reasonPatchDynamic, reasonPatchOpaque, reasonExecFailLine, reasonExecPrintedFail, reasonPatchRuntime, reasonPatchUnscanned,
	detailNotTokenized, detailToolsObject, detailRuntime, detailDynamicCommand, detailUnknownTool, detailWriteStdin, detailInExec, detailMentioned}

// mutatorText finds a shell command that can modify files in text that is not
// interpreted: a dynamic exec_command argument or a script the scanner cannot
// read. The submatch names it.
var mutatorText = regexp.MustCompile(`(?:^|[\s;&|("'` + "`" + `])(sed\s+(?:-[a-zA-Z]*i|--in-place)|perl\s+-[a-zA-Z]*i|gofmt\s+(?:-[a-z]+\s+)*-w|go\s+generate|go\s+mod\s+tidy|git\s+(?:checkout|restore|reset|stash|apply|switch|clean|rm|mv)|find\s[^;&|]*-delete|(?:rm|mv|cp|tee)\s+[-\w./"'$])`)

// mutatorMention names the first such command, or returns "".
func mutatorMention(text string) string {
	m := mutatorText.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	words := strings.Fields(m[1])
	switch words[0] {
	case "sed", "perl":
		return words[0] + " -i"
	case "gofmt":
		return "gofmt -w"
	case "find":
		return "find -delete"
	case "go", "git":
		return strings.Join(words, " ")
	}
	return words[0]
}

// mentionsPatch reports whether text names apply_patch, after decoding \x and
// \u escapes, which can spell an identifier or build a string for eval.
func mentionsPatch(text string) bool {
	if strings.Contains(text, "apply_patch") {
		return true
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) && (text[i+1] == 'u' || text[i+1] == 'x') {
			if v, n, ok := jsEscape(text[i:]); ok && n > 0 {
				b.WriteString(v)
				i += n - 1
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return strings.Contains(b.String(), "apply_patch")
}

func (a *analysis) exec(i int) {
	e := a.events[i]
	src := e.Content
	var args struct {
		Code *string `json:"code"`
	}
	if json.Unmarshal([]byte(src), &args) == nil && args.Code != nil {
		src = *args.Code
	}
	s := parseExec(src)
	if len(s.calls) > 64 {
		a.stop(i, "too many tool calls in a script")
		return
	}
	out := a.execResult(i)
	if s.opaque != "" {
		a.addGap("nested_exec", s.opaque, i)
		if goCheckText.MatchString(src) {
			a.opaqueExecCheck(i, src, reasonExecOpaqueCheck, out)
		}
		if mentionsPatch(src) {
			a.execEdit(i, nil, reasonPatchOpaque, 0, false, out)
		}
		a.execMutatorText(i, src, out)
		return
	}
	if s.runtime != "" {
		a.addGap("nested_exec", fmt.Sprintf(detailRuntime, s.runtime), i)
		// Calls made through eval, globalThis and the like are not scanned.
		if mentionsPatch(src) {
			a.execEdit(i, nil, reasonPatchRuntime, 0, false, out)
		}
	} else if s.unscannedPatch {
		a.execEdit(i, nil, reasonPatchUnscanned, 0, false, out)
	}
	for n, call := range s.calls {
		seq := n + 1
		usable := call.literal && call.unconditional
		switch execToolKind(call.name) {
		case "exec_command":
			var cmd, workdir string
			if usable && call.object != nil {
				c, ok := call.object["cmd"]
				if !ok {
					c = call.object["command"]
				}
				w, hasWorkdir := call.object["workdir"]
				if c.kind == 's' && (!hasWorkdir || w.kind == 's') {
					cmd, workdir = c.value, w.value
				}
			}
			if cmd == "" {
				a.addGap("nested_exec", detailDynamicCommand, i)
				if goCheckText.MatchString(call.argument) {
					a.opaqueExecCheck(i, call.argument, reasonExecDynamicCheck, out)
				}
				a.execMutatorText(i, call.argument, out)
				continue
			}
			dir := e.WorkingDirectory
			if workdir != "" {
				dir = resolve(e.WorkingDirectory, workdir)
			}
			a.execShell(i, s, call, seq, cmd, dir, out)
		case "apply_patch":
			patch := ""
			if usable && call.str != nil {
				patch = call.str.value
			} else if usable && call.object != nil {
				for _, key := range []string{"input", "patch"} {
					if v, ok := call.object[key]; ok && v.kind == 's' {
						patch = v.value
					}
				}
			}
			if !strings.HasPrefix(strings.TrimLeft(patch, " \t\r\n"), "*** Begin Patch") {
				a.execEdit(i, nil, reasonPatchDynamic, seq, s.straight, out)
				continue
			}
			a.execEdit(i, patchPaths(patch, e.WorkingDirectory), "", seq, s.straight, out)
		case "write_stdin":
			a.addGap("unclassified_command", detailWriteStdin, i)
		case "delegated":
			a.addGap("delegated_agent", call.name+" in exec", i)
		case "inert":
		default:
			a.addGap("nested_exec", fmt.Sprintf(detailUnknownTool, call.name), i)
		}
	}
}

// opaqueExecCheck records a check mentioned in exec text that cannot be
// scoped, as before: ambiguous, scoped by the script.
func (a *analysis) opaqueExecCheck(i int, text, reason string, out execOutput) {
	e := a.events[i]
	c := Check{Command: excerpt(text), Scope: Scope{Tool: "go " + goCheckText.FindStringSubmatch(text)[1], Workdir: e.WorkingDirectory, Command: "exec script"}, Outcome: OutcomeAmbiguous, Reason: reason, Request: ref(e), req: i, res: i, nested: true}
	if out.result >= 0 {
		r := ref(a.events[out.result])
		c.Result, c.res = &r, out.result
	}
	a.addGap("ambiguous_check", reason, i)
	a.checks = append(a.checks, c)
}

// changeEnd is the last position at which a call inside an exec script may
// have run: the script's result once it completed or failed, otherwise the
// anchor.
func (a *analysis) changeEnd(out execOutput) int {
	if out.banner == "completed" || out.banner == "failed" {
		return out.result
	}
	return a.anchor
}

// execMutatorText records a command that can modify files named in exec text
// that is not interpreted.
func (a *analysis) execMutatorText(i int, text string, out execOutput) {
	if m := mutatorMention(text); m != "" {
		a.addChange("shell_edit_paths_unknown", fmt.Sprintf(detailMentioned, m), i, a.changeEnd(out))
	}
}

func (a *analysis) execShell(i int, s execScript, call execCall, seq int, cmd, dir string, out execOutput) {
	c := classify(cmd, dir)
	if c.mutator != "" {
		a.addChange("shell_edit_paths_unknown", fmt.Sprintf(detailInExec, c.mutator), i, a.changeEnd(out))
	}
	if c.unknown != "" {
		a.addGap("unclassified_command", fmt.Sprintf(detailInExec, c.unknown), i)
	}
	if !c.check {
		return
	}
	check := Check{Command: excerpt(cmd), Scope: c.scope, Request: ref(a.events[i]), req: i, res: i, nested: true, seq: seq, straight: s.straight}
	if out.result >= 0 {
		r := ref(a.events[out.result])
		check.Result, check.res = &r, out.result
	}
	switch {
	case !c.strict:
		check.Outcome, check.Reason = OutcomeAmbiguous, c.reason
	case out.result < 0:
		check.Outcome, check.Reason = OutcomeNotResult, "no result recorded before the anchor"
	case out.banner == "running":
		check.Outcome, check.Reason = OutcomeNotResult, reasonExecRunning
	case out.banner == "unknown":
		check.Outcome, check.Reason = OutcomeAmbiguous, reasonExecEnvelope
	default:
		execOutcome(&check, s, call, out, c.jsonOutput)
	}
	switch check.Outcome {
	case OutcomeAmbiguous:
		a.addGap("ambiguous_check", check.Reason, i)
	case OutcomeNotResult:
		a.addGap("not_a_check_result", check.Reason, i)
	}
	a.checks = append(a.checks, check)
}

// execOutcome applies the printed-value rules. Printed values are written by
// the script, so they are weaker evidence than a native envelope, and printed
// text alone never establishes a pass.
func execOutcome(c *Check, s execScript, call execCall, out execOutput, jsonOutput bool) {
	// A runtime API such as eval may make calls the scanner cannot see, so the
	// script then never counts as a single-call script.
	single := len(s.calls) == 1 && s.runtime == ""
	var texts []string
	if single {
		for _, p := range out.printed {
			var object struct {
				Output *string `json:"output"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(p)), &object) == nil && object.Output != nil {
				texts = append(texts, *object.Output)
			} else {
				texts = append(texts, p)
			}
		}
	}
	// The printed object for this call: the only result object of a
	// single-call script, or the block at its text statement's position.
	// Both need a completed script: a failed one may have stopped before the
	// call's text statement, leaving only blocks that other statements wrote.
	var printed []string
	switch {
	case !call.direct || out.banner != "completed":
	case s.positional && len(out.printed) == len(s.texts):
		for n, k := range s.texts {
			if k == call.printedBy {
				printed = out.printed[n : n+1]
			}
		}
	case single && len(s.texts) == 1:
		printed = out.printed
	}
	finished, running := printedResults(printed)
	switch {
	case len(finished) == 1 && running == 0:
		code := finished[0].code
		c.ExitCode, c.OutcomeBasis = &code, "exec_printed_result"
		if code == 0 && goFailLine(finished[0].output) {
			// The script wrote this object; a failure line in its own output
			// contradicts the printed exit code.
			c.Outcome, c.Reason = OutcomeAmbiguous, reasonExecPrintedFail
			return
		}
		applyCheckResult(c, code != 0, finished[0].output, jsonOutput)
		return
	case len(finished) == 0 && running == 1:
		c.Outcome, c.Reason = OutcomeNotResult, reasonExecPrintedRun
		return
	}
	if single && !s.failMarks && goFailLine(strings.Join(texts, "\n")) {
		c.Outcome, c.OutcomeBasis, c.Reason = OutcomeFail, "go_output_fail_line", reasonExecFailLine
		return
	}
	c.Outcome, c.Reason = OutcomeAmbiguous, reasonExecNoExit
}

type printedResult struct {
	code   int
	output string
}

// printedResults reads printed exec_command result objects: they have
// chunk_id, wall_time_seconds and an output string, and either an integer
// exit_code (finished) or a session_id (still running).
func printedResults(printed []string) (finished []printedResult, running int) {
	for _, p := range printed {
		object := uniqueObject(p)
		if object == nil {
			continue
		}
		var output string
		_, chunk := object["chunk_id"]
		_, wall := object["wall_time_seconds"]
		if json.Unmarshal(object["output"], &output) != nil || !chunk || !wall {
			continue
		}
		var code *int
		if json.Unmarshal(object["exit_code"], &code) == nil && code != nil {
			if code != nil && *code == 0 && !consistentProcessEnvelope(p) {
				continue
			}
			finished = append(finished, printedResult{*code, output})
		} else if _, ok := object["session_id"]; ok {
			running++
		}
	}
	return finished, running
}

// goFailLine finds a go failure line: "--- FAIL:", "FAIL\t<pkg>",
// "FAIL <pkg>", or a final "FAIL" line without any "ok" package line.
func goFailLine(text string) bool {
	last, ok := "", false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--- FAIL:") || strings.HasPrefix(line, "FAIL\t") || strings.HasPrefix(line, "FAIL ") && len(strings.TrimSpace(line)) > len("FAIL") {
			return true
		}
		if strings.HasPrefix(trimmed, "ok ") || strings.HasPrefix(trimmed, "ok\t") {
			ok = true
		}
		if trimmed != "" {
			last = trimmed
		}
	}
	return last == "FAIL" && !ok
}

// execEdit records an apply_patch call inside exec as a counted possible
// edit. Without literal paths it is also an edit_in_exec_paths_unknown gap.
func (a *analysis) execEdit(i int, paths []string, dynamic string, seq int, straight bool, out execOutput) {
	tool := "apply_patch in exec"
	e := Edit{Tool: tool, Paths: paths, Status: "outcome_unknown", Counted: true, Request: ref(a.events[i]), req: i, end: i, nested: true, seq: seq, straight: straight}
	if e.Paths == nil {
		e.Paths = []string{}
	}
	if dynamic != "" {
		a.addGap("edit_in_exec_paths_unknown", dynamic, i)
	}
	if out.result >= 0 {
		r := ref(a.events[out.result])
		e.Result = &r
	}
	switch out.banner {
	case "completed", "failed":
		e.end, e.OutcomeBasis, e.Reason = out.result, "exec_script_banner", reasonPatchCompleted
		if out.banner == "failed" {
			e.Reason = reasonPatchFailed
		}
	default:
		// No finished script: the edit may have completed at any point before
		// the anchor, so no later check is ordered after it.
		e.end = a.anchor
		detail := tool
		if out.result >= 0 {
			detail += ": " + reasonExecRunning
			if out.banner == "unknown" {
				detail = tool + ": " + reasonExecEnvelope
			}
		}
		a.addGap("edit_without_result", detail, i)
	}
	a.edits = append(a.edits, e)
}
