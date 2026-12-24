package policy

import (
	"bytes"
	"io"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Only explain changes to explicit YAML keys. Never resolve includes, expand
// aliases, evaluate conditions or interpret command strings.
func workflowSignals(name string, a, b []byte) []string {
	if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
		return nil
	}
	left, ok := workflowTree(a)
	right, ok2 := workflowTree(b)
	if !ok || !ok2 {
		return []string{"configuration_unparsed"}
	}
	found := map[string]bool{}
	var walk func(any, any)
	walk = func(x, y any) {
		m, _ := x.(map[string]any)
		n, _ := y.(map[string]any)
		key := func(k string) {
			if reflect.DeepEqual(m[k], n[k]) {
				return
			}
			switch k {
			case "on", "trigger", "triggers", "pr":
				found["workflow_trigger_changed"] = true
			case "if", "only", "except", "rules", "condition", "when", "branches", "paths", "paths-ignore":
				found["workflow_condition_changed"] = true
			case "run", "script", "commands", "uses", "steps", "tasks":
				found["workflow_execution_changed"] = true
			case "continue-on-error", "allow_failure", "continueOnError", "fail-fast":
				found["workflow_failure_policy_changed"] = true
			case "needs", "dependsOn", "requires":
				found["workflow_dependencies_changed"] = true
			case "jobs":
				old, _ := m[k].(map[string]any)
				current, isMap := n[k].(map[string]any)
				if isMap || n[k] == nil {
					for id := range old {
						if _, ok := current[id]; !ok {
							found["workflow_job_removed"] = true
						}
					}
				}
			}
			walk(m[k], n[k])
		}
		for k := range m {
			key(k)
		}
		for k := range n {
			if _, exists := m[k]; !exists {
				key(k)
			}
		}
		l, _ := x.([]any)
		r, _ := y.([]any)
		for i := 0; i < max(len(l), len(r)); i++ {
			var p, q any
			if i < len(l) {
				p = l[i]
			}
			if i < len(r) {
				q = r[i]
			}
			walk(p, q)
		}
	}
	walk(left, right)
	var out []string
	for s := range found {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func workflowTree(data []byte) (map[string]any, bool) {
	if data == nil {
		return nil, true
	}
	var doc yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(data))
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || d.Decode(&yaml.Node{}) != io.EOF {
		return nil, false
	}
	var parse func(*yaml.Node, int) (any, bool)
	parse = func(n *yaml.Node, depth int) (any, bool) {
		if depth > 48 || n.Anchor != "" {
			return nil, false
		}
		switch n.Kind {
		case yaml.MappingNode:
			m := map[string]any{}
			for i := 0; i < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || k.Anchor != "" || k.Value == "<<" {
					return nil, false
				}
				if _, dup := m[k.Value]; dup {
					return nil, false
				}
				child, ok := parse(n.Content[i+1], depth+1)
				if !ok {
					return nil, false
				}
				m[k.Value] = child
			}
			return m, true
		case yaml.SequenceNode:
			list := make([]any, len(n.Content))
			for i, item := range n.Content {
				v, ok := parse(item, depth+1)
				if !ok {
					return nil, false
				}
				list[i] = v
			}
			return list, true
		case yaml.ScalarNode:
			return [2]string{n.Tag, n.Value}, true
		}
		return nil, false
	}
	obj, ok := parse(doc.Content[0], 0)
	m, isMap := obj.(map[string]any)
	return m, ok && isMap
}
