package action

import "testing"

func TestRecognizeSupportedShell(t *testing.T) {
	cases := []struct {
		tool, raw, op, repo string
		num                 int
		head                string
	}{
		{"exec_command", `{"cmd":"gh pr view 237 -R acme/widget"}`, PRView, "acme/widget", 237, ""},
		{"Bash", `{"command":"gh -R acme/widget pr merge 237 --merge --match-head-commit 0123456789abcdef0123456789abcdef01234567"}`, PRMerge, "acme/widget", 237, "0123456789abcdef0123456789abcdef01234567"},
		{"shell_command", `{"command":"gh pr create --title 'Fix it' --body 'A description'"}`, PRCreate, "", 0, ""},
		{"shell", `{"command":"git push origin main"}`, Push, "", 0, ""},
		{"exec_command", `{"cmd":"gh workflow run ci.yml"}`, WorkflowRun, "", 0, ""},
		{"exec_command", `{"cmd":"gh run rerun 1234"}`, WorkflowRerun, "", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			got := Recognize(tc.tool, tc.raw)
			if got.Operation != tc.op || got.Repository != tc.repo || got.Number != tc.num || got.Head != tc.head {
				t.Fatalf("got %#v", got)
			}
		})
	}
}

func TestRecognizeRejectsAmbiguousOrUnsafeInputs(t *testing.T) {
	inputs := []string{
		`{"cmd":"gh pr view 1 && gh pr merge 1"}`,
		`{"cmd":"gh pr view $N"}`,
		`{"cmd":"gh pr view 1-3"}`,
		`{"cmd":"gh pr merge 1 --merge --squash"}`,
		`{"cmd":"gh pr merge 1 --match-head-commit xyz"}`,
		`{"cmd":"gh pr view 1 -R acme/widget -R other/repo"}`,
		`{"cmd":"gh pr view 1","command":"git push origin main"}`,
		`{"cmd":"gh pr view 1","cmd":"gh pr merge 1"}`,
		`{"cmd":"gh pr view 1\ngh pr merge 1"}`,
		`{"cmd":"gh pr view 1","nested":{"x":1,"x":2}}`,
		`{"cmd":"gh pr view 1"} trailing`,
	}
	for _, raw := range inputs {
		if got := Recognize("exec_command", raw); got.Operation != Unknown {
			t.Errorf("accepted %s as %#v", raw, got)
		}
	}
}

func TestRecognizeDirectMCPAndREST(t *testing.T) {
	got := Recognize("mcp__github__merge_pull_request", `{"owner":"acme","repo":"widget","pull_number":8,"merge_method":"squash"}`)
	if got.Operation != PRMerge || got.Repository != "acme/widget" || got.Number != 8 {
		t.Fatalf("got %#v", got)
	}
	if got := Recognize("mcp__github__pull_request_read", `{"owner":"acme","repo":"widget","pull_number":8,"method":"get"}`); got.Operation != PRView {
		t.Fatalf("got %#v", got)
	}
	if got := Recognize("exec_command", `{"cmd":"gh api -X PUT repos/acme/widget/pulls/8/merge"}`); got.Operation != PRMerge || got.Number != 8 {
		t.Fatalf("got %#v", got)
	}
	if got := Recognize("mcp__github__merge_pull_request", `{"owner":"acme","repo":"widget","pull_number":8,"opts":{"x":1,"x":2}}`); got.Operation != Unknown {
		t.Fatalf("got %#v", got)
	}
}

func TestValidRepository(t *testing.T) {
	for _, s := range []string{"acme/widget", "a-b/c_d"} {
		if !ValidRepository(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", "../widget", "acme/..", "a/b/c", "équipe/repo"} {
		if ValidRepository(s) {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestUnknownShapes(t *testing.T) {
	for _, raw := range []string{
		`{"command":"gh pr merge 237"}`,
		`{"cmd":"gh api -X GET -X PUT repos/a/b/pulls/4/merge"}`,
		`{"cmd":"gh api repos/a/b/pulls/123456789012345678901234567890"}`,
		`{"cmd":"git push --dry-run"}`,
		`{"cmd":"gh pr merge 237 -R other/repo # comment"}`,
		`{"cmd":"gh workflow run ci.yml -R a/b -R c/d"}`,
	} {
		if got := Recognize("exec_command", raw); got.Operation != Unknown {
			t.Errorf("unexpected intent %+v", got)
		}
	}
	if got := Recognize("shell", `{"command":["gh pr","view","27"]}`); got.Operation != Unknown {
		t.Fatal(got)
	}
}
