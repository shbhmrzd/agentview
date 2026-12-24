package checkdiff

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

var errJUnit = errors.New("invalid JUnit XML")

type junitFrame struct {
	name    string
	id      ID
	status  Status
	counts  map[string]int
	seen    map[string]int
	outcome string
}

// ParseJUnit reads the deliberately small, portable JUnit XML subset used by
// common test runners. Error text is intentionally independent of input.
func ParseJUnit(data []byte) (Run, error) {
	r := Run{Tests: make(map[ID]Status)}
	if len(data) == 0 || len(data) > MaxBytes {
		return r, errJUnit
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	depth, roots := 0, 0
	declaredXML := false
	cases := 0
	var stack []junitFrame
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return r, errJUnit
		}
		switch t := tok.(type) {
		case xml.Directive:
			return r, errJUnit
		case xml.ProcInst:
			if roots != 0 || declaredXML || t.Target != "xml" {
				return r, errJUnit
			}
			declaredXML = true
		case xml.StartElement:
			depth++
			if depth > 8 {
				return r, errJUnit
			}
			name := t.Name.Local
			if t.Name.Space != "" {
				return r, errJUnit
			}
			if depth == 1 {
				roots++
				if roots != 1 || (name != "testsuite" && name != "testsuites") {
					return r, errJUnit
				}

				root := junitFrame{name: name, counts: declared(t.Attr), seen: map[string]int{}}
				attrs := map[string]bool{}
				for _, a := range t.Attr {
					if a.Name.Space != "" || attrs[a.Name.Local] {
						return r, errJUnit
					}
					attrs[a.Name.Local] = true
					if name == "testsuite" && a.Name.Local == "name" {
						root.id.Name = a.Value
					}
				}
				if name == "testsuite" && (strings.TrimSpace(root.id.Name) == "" || len(root.id.Name) > 4096) {
					return r, errJUnit
				}
				stack = append(stack, root)
				if stack[0].counts == nil {
					return r, errJUnit
				}
				continue
			}
			p := stack[len(stack)-1].name
			allowed := (p == "testsuites" && name == "testsuite") || (p == "testsuite" && (name == "testcase" || name == "properties" || name == "system-out" || name == "system-err")) || (p == "properties" && name == "property") || (p == "testcase" && (name == "failure" || name == "error" || name == "skipped" || name == "system-out" || name == "system-err"))
			if !allowed {
				return r, errJUnit
			}
			f := junitFrame{name: name, counts: declared(t.Attr), seen: map[string]int{}}
			attrs := map[string]bool{}
			for _, a := range t.Attr {
				if a.Name.Space != "" || attrs[a.Name.Local] {
					return r, errJUnit
				}
				attrs[a.Name.Local] = true
				if name == "testsuite" && a.Name.Local == "name" {
					f.id.Name = a.Value
				}
			}
			if name == "testsuite" && (strings.TrimSpace(f.id.Name) == "" || len(f.id.Name) > 4096) {
				return r, errJUnit
			}
			if (name == "testsuite" || name == "testsuites") && f.counts == nil {
				return r, errJUnit
			}
			if name == "testcase" {
				var class, caseName, state, result string
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "classname":
						class = a.Value
					case "name":
						caseName = a.Value
					case "status":
						state = a.Value
					case "result":
						result = a.Value
					case "time", "file", "line", "assertions", "id", "class", "timestamp":
						// Common metadata. Unknown fields may encode outcomes.
					default:
						return r, errJUnit
					}
				}
				cases++
				if cases > MaxTests || strings.TrimSpace(caseName) == "" || len(caseName) > 4096 || len(class) > 4096 || (attrs["status"] && attrs["result"]) || (attrs["status"] && state == "") || (attrs["result"] && result == "") {
					return r, errJUnit
				}
				if result != "" {
					state = result
				}
				suite := ""
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i].name == "testsuite" {
						suite = stack[i].id.Name
						break
					}
				}
				f.id = ID{Suite: suite, Class: class, Name: caseName}
				f.status = Passed
				switch strings.ToLower(state) {
				case "", "run", "passed", "success", "pass":
				case "notrun", "not-run", "unknown", "unrun", "disabled":
					f.status = Unknown
					r.Incomplete = true
				case "skipped", "ignored":
					f.status = Skipped
				case "failed", "fail", "error":
					f.status = Failed
					f.outcome = strings.ToLower(state)
					r.Failed = true
				default:
					return r, errJUnit
				}
			}
			stack = append(stack, f)
		case xml.EndElement:
			if depth <= 0 || len(stack) == 0 || stack[len(stack)-1].name != t.Name.Local {
				return r, errJUnit
			}
			f := stack[len(stack)-1]
			if f.name == "testcase" {
				if prior, ok := r.Tests[f.id]; ok {
					r.Tests[f.id] = Unknown
					r.Incomplete = true
					if prior == Failed || f.status == Failed {
						r.Failed = true
					}
				} else {
					if len(r.Tests) >= MaxTests {
						return r, errJUnit
					}
					r.Tests[f.id] = f.status
				}
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i].name == "testsuite" {
						stack[i].seen["tests"]++
						if f.status == Failed {
							if f.outcome == "error" {
								stack[i].seen["errors"]++
							} else {
								stack[i].seen["failures"]++
							}
						}
						if f.status == Skipped {
							stack[i].seen["skipped"]++
						}
						break
					}
				}
			}
			if f.name == "failure" || f.name == "error" || f.name == "skipped" {
				parent := &stack[len(stack)-2]
				if parent.seen["outcome"] > 0 {
					return r, errJUnit
				}
				parent.seen["outcome"]++
			}
			if f.name == "failure" || f.name == "error" {
				if len(stack) < 2 || stack[len(stack)-2].name != "testcase" {
					return r, errJUnit
				}
				stack[len(stack)-2].status = Failed
				stack[len(stack)-2].outcome = f.name
				r.Failed = true
			}
			if f.name == "skipped" {
				if len(stack) < 2 || stack[len(stack)-2].name != "testcase" {
					return r, errJUnit
				}
				if stack[len(stack)-2].status != Failed {
					stack[len(stack)-2].status = Skipped
				}
			}
			if f.name == "testsuite" {
				if f.counts == nil {
					return r, errJUnit
				}
				for k, v := range f.counts {
					if v >= 0 && f.seen[k] != v {
						r.Incomplete = true
					}
				}
				if len(stack) > 1 && stack[len(stack)-2].name == "testsuites" {
					for k, v := range f.seen {
						stack[len(stack)-2].seen[k] += v
					}
				}
			}
			if f.name == "testsuites" {
				for k, v := range f.counts {
					if v >= 0 && f.seen[k] != v {
						r.Incomplete = true
					}
				}
			}
			stack = stack[:len(stack)-1]
			depth--
		case xml.CharData:
			// Character data is allowed only in known metadata/payload elements.
			if len(stack) == 0 {
				if strings.TrimSpace(string(t)) != "" {
					return r, errJUnit
				}
			} else {
				n := stack[len(stack)-1].name
				if n != "system-out" && n != "system-err" && n != "failure" && n != "error" && n != "skipped" && n != "property" {
					if strings.TrimSpace(string(t)) != "" {
						return r, errJUnit
					}
				}
			}
		case xml.Comment:
			// Comments carry no test result information.
		default:
			return r, errJUnit
		}
	}
	if roots != 1 || depth != 0 || len(stack) != 0 {
		return r, errJUnit
	}
	if len(r.Tests) > MaxTests {
		return r, errJUnit
	}
	return r, nil
}

func declared(attrs []xml.Attr) map[string]int {
	m := map[string]int{"tests": -1}
	for _, a := range attrs {
		switch a.Name.Local {
		case "tests", "failures", "errors", "skipped", "disabled":
			n, e := strconv.Atoi(a.Value)
			if e != nil || n < 0 {
				return nil
			}
			m[a.Name.Local] = n
		}
	}
	return m
}
