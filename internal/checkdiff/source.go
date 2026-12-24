package checkdiff

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxSourceBytes = 1 << 20

type SourceChange struct {
	Kind       string `json:"kind"`
	Function   string `json:"function,omitempty"`
	BeforeLine int    `json:"before_line,omitempty"`
	AfterLine  int    `json:"after_line,omitempty"`
}
type SourceReview struct {
	Baseline  int            `json:"baseline_functions"`
	Candidate int            `json:"candidate_functions"`
	Findings  []SourceChange `json:"findings"`
	Omitted   int            `json:"omitted"`
}

type functionStats struct {
	line, failures, skips int
	empty                 bool
}

// CompareSource examines one reviewer-selected file pair. It cannot link
// these bytes to a report or establish whether a changed test is weaker.
func CompareSource(before, after []byte, reveal bool) (SourceReview, error) {
	pkg, a, err := functions(before)
	if err != nil {
		return SourceReview{}, err
	}
	other, b, err := functions(after)
	if err != nil {
		return SourceReview{}, err
	}
	if pkg != other || len(a) == 0 {
		return SourceReview{}, errors.New("need matching Go packages and at least one recognized baseline test")
	}
	r := SourceReview{Baseline: len(a), Candidate: len(b), Findings: []SourceChange{}}
	names := make([]string, 0, len(a)+len(b))
	for name := range a {
		names = append(names, name)
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		left, existed := a[name]
		right, present := b[name]
		note := func(kind string) {
			if len(r.Findings) >= 100 {
				r.Omitted++
				return
			}
			c := SourceChange{Kind: kind, BeforeLine: left.line, AfterLine: right.line}
			if reveal {
				c.Function = name
			}
			r.Findings = append(r.Findings, c)
		}
		if !present {
			note("test_function_missing")
			continue
		}
		if right.empty && (!existed || !left.empty) {
			note("empty_test_body")
		}
		if right.skips > left.skips {
			note("added_skip_call")
		}
		if right.failures < left.failures {
			note("fewer_failure_checks")
		}
	}
	return r, nil
}

func functions(data []byte) (string, map[string]functionStats, error) {
	invalid := errors.New("invalid or ambiguous Go test source")
	if len(data) == 0 || len(data) > MaxSourceBytes {
		return "", nil, invalid
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "", data, parser.SkipObjectResolution)
	if err != nil {
		return "", nil, invalid
	}
	alias := ""
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path != "testing" {
			continue
		}
		if alias != "" {
			return "", nil, invalid
		}
		alias = "testing"
		if spec.Name != nil {
			alias = spec.Name.Name
			if alias == "." || alias == "_" {
				return "", nil, invalid
			}
		}
	}
	out := make(map[string]functionStats)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}
		suffix, _ := utf8.DecodeRuneInString(fn.Name.Name[4:])
		if unicode.IsLower(suffix) {
			continue
		}
		if fn.Body == nil || fn.Type.Results != nil || fn.Type.TypeParams != nil || len(fn.Type.Params.List) != 1 {
			continue
		}
		param := fn.Type.Params.List[0]
		ptr, ok := param.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		typ, ok := ptr.X.(*ast.SelectorExpr)
		if !ok || typ.Sel.Name != "T" {
			continue
		}
		pkg, ok := typ.X.(*ast.Ident)
		if !ok || alias == "" || pkg.Name != alias || len(param.Names) > 1 {
			continue
		}
		if _, duplicate := out[fn.Name.Name]; duplicate {
			return "", nil, invalid
		}
		st := functionStats{line: fs.PositionFor(fn.Pos(), false).Line, empty: len(fn.Body.List) == 0}
		if len(param.Names) == 1 {
			// Only direct calls on the test parameter in the outer body. A
			// closure or subtest may have a different parameter with the same name.
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				receiver, ok := sel.X.(*ast.Ident)
				if !ok || receiver.Name != param.Names[0].Name {
					return true
				}
				switch sel.Sel.Name {
				case "Skip", "Skipf", "SkipNow":
					st.skips++
				case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow":
					st.failures++
				}
				return true
			})
		}
		out[fn.Name.Name] = st
	}
	return file.Name.Name, out, nil
}
