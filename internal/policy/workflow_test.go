package policy

import (
	"slices"
	"testing"
)

func TestWorkflowSignals(t *testing.T) {
	a := []byte("on: push\njobs:\n  integration: {steps: [{run: verify}]}\n  unit: {needs: integration}\n")
	b := []byte("on: pull_request\njobs:\n  unit:\n    if: false\n    continue-on-error: true\n")
	got := workflowSignals("ci.yml", a, b)
	for _, want := range []string{"workflow_job_removed", "workflow_trigger_changed", "workflow_execution_changed", "workflow_failure_policy_changed", "workflow_dependencies_changed", "workflow_condition_changed"} {
		if !slices.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if len(workflowSignals("ci.yaml", a, append(a, []byte("# allow_failure: true")...))) != 0 {
		t.Fatal("comment interpreted as policy")
	}
	if got := workflowSignals("pipeline.yml", []byte("test:\n  script: test\n"), []byte("test:\n  script: build\n  allow_failure: true")); !slices.Equal(got, []string{"workflow_execution_changed", "workflow_failure_policy_changed"}) {
		t.Fatal(got)
	}
	for _, bad := range []string{"jobs: {}\njobs: {}", "x: &a 1\ny: *a", "a: 1\n---\nb: 2", "foo: ["} {
		if !slices.Equal(workflowSignals("ci.yml", a, []byte(bad)), []string{"configuration_unparsed"}) {
			t.Fatal("ambiguous input")
		}
	}
}
