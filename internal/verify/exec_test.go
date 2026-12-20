package verify

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestJSStrings(t *testing.T) {
	for _, test := range []struct {
		src, want string
		dynamic   bool
	}{
		{`"a\nb\tc"`, "a\nb\tc", false},
		{`'it\'s "x"'`, `it's "x"`, false},
		{`"say \"hi\" \\ done"`, `say "hi" \ done`, false},
		{`"\x41B\u{43}"`, "ABC", false},
		{`"😀"`, "\U0001F600", false},
		{"\"a\\\nb\"", "ab", false},
		{"\"a\\\r\nb\"", "ab", false},
		{`"\0"`, "\x00", false},
		{`"\$ \q"`, "$ q", false},
		{"`line1\r\nline2 \\` \\${x}`", "line1\nline2 ` ${x}", false},
		{"`*** Begin Patch\n*** Add File: a.go\n`", "*** Begin Patch\n*** Add File: a.go\n", false},
		{`"\101"`, "", true},
		{`"\uD83D"`, "", true},
		{"`a ${b} c`", "a  c", true},
	} {
		toks, ok := lexJS(test.src)
		if !ok || len(toks) == 0 || toks[0].kind != 's' {
			t.Errorf("%s: not lexed: %v %+v", test.src, ok, toks)
			continue
		}
		if toks[0].dynamic != test.dynamic || !test.dynamic && toks[0].value != test.want {
			t.Errorf("%s = %q dynamic=%v, want %q dynamic=%v", test.src, toks[0].value, toks[0].dynamic, test.want, test.dynamic)
		}
	}
	for _, src := range []string{`"unterminated`, "'line\nbreak'", "`open", "/* open", "(", "a)", "x = /re", "tool\\u0073.exec_command()", "#private", "@decorator"} {
		if _, ok := lexJS(src); ok {
			t.Errorf("%q lexed", src)
		}
	}
}

func TestExecScriptScan(t *testing.T) {
	type call struct {
		name                             string
		literal, simple, awaited, direct bool
	}
	for _, test := range []struct {
		src      string
		opaque   bool
		runtime  string
		straight bool
		calls    []call
	}{
		{src: `text(await tools.exec_command({cmd: "go test ./...", "yield_time_ms": 1000, tty: false, prefix: ["a", 1],}))`, straight: true, calls: []call{{"exec_command", true, true, true, true}}},
		{src: "const r = await tools.exec_command({cmd: 'x'})\ntext(JSON.stringify(r, null, 2))\nconst n = r.output.trim().length", straight: true, calls: []call{{"exec_command", true, true, true, true}}},
		{src: "const r = await tools.exec_command({cmd: 'x'}); r.exit_code = 0; text(r)", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: "const r = await tools.exec_command({cmd: 'x'}); text({...r, exit_code: 0})", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: "const r = await tools.exec_command({cmd: 'x'}); log(r); text(r)", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: "const {output} = await tools.exec_command({cmd: 'x'}); text(output)", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: `await tools.apply_patch("*** Begin Patch\n*** End Patch\n")` + "\n" + `await tools.exec_command({cmd: "go test ./..."});`, straight: true, calls: []call{{"apply_patch", true, true, true, false}, {"exec_command", true, true, true, false}}},
		{src: `if (x) await tools.exec_command({cmd: "a"})`, calls: []call{{"exec_command", true, false, true, false}}},
		{src: "if (x)\n  await tools.exec_command({cmd: \"a\"})", calls: []call{{"exec_command", true, false, true, false}}},
		{src: "const r = await tools.exec_command({cmd: 'a'})\nif (r.exit_code) text(r.output)\nawait tools.exec_command({cmd: 'b'})", calls: []call{{"exec_command", true, true, true, false}, {"exec_command", true, false, true, false}}},
		{src: `await Promise.all([tools.exec_command({cmd: "a"}), tools.apply_patch("*** Begin Patch")])`, calls: []call{{"exec_command", true, true, false, false}, {"apply_patch", true, true, false, false}}},
		{src: `tools.exec_command({cmd: "a"})`, calls: []call{{"exec_command", true, true, false, false}}},
		{src: "for (const p of ps) {\n  await tools.exec_command({cmd: `go test ${p}`})\n}", calls: []call{{"exec_command", false, false, true, false}}},
		{src: "async function f() { await tools.exec_command({cmd: 'go test ./...'}) }\nawait f()", calls: []call{{"exec_command", true, false, true, false}}},
		{src: `x ? await tools.exec_command({cmd: "a"}) : null`, calls: []call{{"exec_command", true, false, true, false}}},
		{src: "await tools.exec_command({cmd: \"a\"})\n(x)", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: "text((await tools.exec_command({cmd: \"a\"})).output)", straight: true, calls: []call{{"exec_command", true, true, true, false}}},
		{src: "const r = await tools.exec_command({cmd: \"a\"}).catch(e => e)", calls: []call{{"exec_command", true, false, true, false}}},
		{src: "await tools.exec_command({cmd: \"a\"}); await tools.exec_command({cmd: \"b\"})", straight: true, calls: []call{{"exec_command", true, true, true, false}, {"exec_command", true, true, true, false}}},
		{src: "const [a, b] = [await tools.exec_command({cmd: \"a\"}), await tools.exec_command({cmd: \"b\"})]", calls: []call{{"exec_command", true, true, true, false}, {"exec_command", true, true, true, false}}},
		{src: `await tools.exec_command({cmd: command})`, straight: true, calls: []call{{"exec_command", false, true, true, false}}},
		{src: `await tools.exec_command({cmd})`, straight: true, calls: []call{{"exec_command", false, true, true, false}}},
		{src: `await tools.exec_command({cmd: "a", env: {A: "1"}})`, straight: true, calls: []call{{"exec_command", false, true, true, false}}},
		{src: `await tools.exec_command({cmd: "a"}, extra)`, straight: true, calls: []call{{"exec_command", false, true, true, false}}},
		{src: "const re = /tools.exec_command\\(/g; // tools.exec_command({cmd: 'rm x'})\n/* tools.apply_patch('x') */ await tools.view_image({path: \"/x.png\"})", straight: true, calls: []call{{"view_image", true, true, true, false}}},
		{src: `await tools.clock__curr_time({})`, straight: true, calls: []call{{"clock__curr_time", true, true, true, false}}},
		{src: `eval("tools.exec_command({cmd: 'rm x'})")`, runtime: "eval"},
		{src: "const t = tools; await t.exec_command({cmd: 'a'})", opaque: true},
		{src: `await tools["exec_command"]({cmd: "a"})`, opaque: true},
		{src: `await tools.functions.exec_command({cmd: "a"})`, opaque: true},
		{src: `await tools.exec_command({cmd: "a"`, opaque: true},
	} {
		s := parseExec(test.src)
		if (s.opaque != "") != test.opaque || s.runtime != test.runtime || s.straight != test.straight || len(s.calls) != len(test.calls) {
			t.Errorf("%q: %+v", test.src, s)
			continue
		}
		for i, c := range s.calls {
			got := call{c.name, c.literal, c.unconditional, c.awaited, c.direct}
			if got != test.calls[i] {
				t.Errorf("%q call %d = %+v, want %+v", test.src, i, got, test.calls[i])
			}
		}
	}
	if s := parseExec(`text("FAIL")`); !s.failMarks {
		t.Error("FAIL literal not noticed")
	}
}

func TestExecToolKinds(t *testing.T) {
	for name, want := range map[string]string{
		"exec_command": "exec_command", "apply_patch": "apply_patch", "write_stdin": "write_stdin",
		"web__run": "inert", "clock__curr_time": "inert", "view_image": "inert", "goals__get_goal": "inert", "update_plan": "inert",
		"spawn_agent": "delegated", "collaboration__spawn_agent": "delegated", "send_message": "delegated", "wait_agent": "inert",
		"mcp__srv__get_issue": "inert", "mcp__srv__atlassian_getJiraIssue": "inert", "mcp__srv__searchPages": "inert", "mcp__srv__update_running_summary": "inert",
		"mcp__srv__update_issue": "unknown", "mcp__srv__create_page": "unknown", "mcp__srv__list_and_delete": "unknown", "mcp__srv__userInfo": "unknown",
		"image_gen__imagegen": "unknown", "exec": "unknown", "custom": "unknown",
	} {
		if got := execToolKind(name); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
}

func TestGoFailLine(t *testing.T) {
	for text, want := range map[string]bool{
		"--- FAIL: TestX (0.00s)\n":            true,
		"    --- FAIL: TestX/sub (0.00s)\n":    true,
		"FAIL\texample/a\t0.01s\n":             true,
		"FAIL example/a [build failed]\n":      true,
		"x_test.go:3: oops\nFAIL\n":            true,
		"ok  \texample/a\t0.01s\nFAIL\n":       false,
		"ok  \texample/a\t0.01s\n":             false,
		"FAILED to connect\n":                  false,
		"PASS\n":                               false,
		"":                                     false,
		"FAIL\n--- extra\nok  \texample/a\t1s": false,
	} {
		if got := goFailLine(text); got != want {
			t.Errorf("%q = %v, want %v", text, got, want)
		}
	}
}

// Exec cases that need no fixture file.
func TestExecEvents(t *testing.T) {
	src := func(off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: 1, Offset: off, EndOffset: off + 10}
	}
	exec := func(id string, off int64, script string) observe.Event {
		return observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "exec", ToolCallID: id, Source: src(off), Content: script, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	result := func(req observe.Event, off int64, blocks ...string) observe.Event {
		r := req
		var out []map[string]string
		for _, b := range blocks {
			out = append(out, map[string]string{"type": "input_text", "text": b})
		}
		data, _ := json.Marshal(out)
		return observe.Event{Agent: "codex", Kind: "tool.result", ToolName: req.ToolName, ToolCallID: req.ToolCallID, Source: src(off), Content: string(data), ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &r}}
	}
	reply := observe.Event{Agent: "codex", Kind: "message.assistant", Source: src(900)}
	gapTypes := func(r Report) map[string]int {
		types := map[string]int{}
		for _, g := range r.Gaps {
			types[g.Type] = g.Count
		}
		return types
	}
	patch := `"*** Begin Patch\n*** Update File: a.go\n@@\n-x\n+y\n*** End Patch\n"`
	printed := `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"original_token_count":1,"output":"ok  \tx/a\t0.1s\n"}`

	// A script has only one enclosing result record. The later awaited
	// invocation is still newer even though its result shares that offset.
	serial := exec("x", 10, strings.Repeat(`text(await tools.exec_command({cmd:"go test ./..."}));`, 2))
	failedSecond := `{"chunk_id":"d","wall_time_seconds":1,"exit_code":1,"output":"FAIL"}`
	series := Analyze([]observe.Event{serial, result(serial, 20, "Script completed\nOutput:\n", printed, failedSecond), reply})
	if len(series.Scopes) != 1 || series.Scopes[0].Status != FailingLatest || len(series.Scopes[0].Checks) != 2 || !series.Scopes[0].Checks[1].Latest {
		t.Fatalf("latest serial result: %+v", series.Scopes)
	}
	for _, bad := range []string{
		`{"chunk_id":"c","wall_time_seconds":"junk","exit_code":0,"output":"ok cart 0.1s"}`,
		`{"chunk_id":"c","wall_time_seconds":1,"session_id":4,"exit_code":0,"output":"ok cart 0.1s"}`,
	} {
		single := exec("x", 10, `text(await tools.exec_command({cmd:"go test ./..."}));`)
		report := Analyze([]observe.Event{single, result(single, 20, "Script completed\nOutput:\n", bad), reply})
		if len(report.Scopes) != 1 || report.Scopes[0].Status != OnlyAmbiguous {
			t.Fatalf("invalid printed result: %+v", report.Scopes)
		}
	}

	// Promise.all runs its calls concurrently: the literal patch is a possible
	// edit with its paths, and the check is not ordered against it.
	x := exec("x", 10, "await Promise.all([tools.apply_patch("+patch+"), tools.exec_command({cmd: \"go test ./...\"})])")
	r := Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if got := gapTypes(r); len(r.Edits) != 1 || strings.Join(r.Edits[0].Paths, " ") != "/w/a.go" || !r.Edits[0].Counted || got["ambiguous_check"] != 1 || len(got) != 1 {
		t.Fatalf("Promise.all: edits=%+v gaps=%+v", r.Edits, got)
	}
	if c := r.Scopes[0].Checks[0]; c.Scope.Command != "" || c.Relation != "ordering_not_established" || c.Outcome != OutcomeAmbiguous {
		t.Fatalf("Promise.all check: %+v", c)
	}
	// A literal patch in a loop is dynamic: a possible edit with unknown paths.
	x = exec("x", 10, "for (const p of ps) {\n  await tools.apply_patch("+patch+")\n}")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if got := gapTypes(r); len(r.Edits) != 1 || len(r.Edits[0].Paths) != 0 || got["edit_in_exec_paths_unknown"] != 1 {
		t.Fatalf("loop patch: edits=%+v gaps=%+v", r.Edits, got)
	}

	// Straight line: the check follows the patch. Reversed, it precedes it.
	x = exec("x", 10, "await tools.apply_patch("+patch+")\nawait tools.exec_command({cmd: \"go test ./...\"})")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if c := r.Scopes[0].Checks[0]; c.Relation != "after_last_edit" || c.Outcome != OutcomeAmbiguous {
		t.Fatalf("straight line: %+v", c)
	}
	x = exec("x", 10, "await tools.exec_command({cmd: \"go test ./...\"})\nawait tools.apply_patch("+patch+")")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if c := r.Scopes[0].Checks[0]; c.Relation != "predates_last_edit" {
		t.Fatalf("straight line, check first: %+v", c)
	}
	// Not awaited: the calls may overlap.
	x = exec("x", 10, "tools.apply_patch("+patch+")\nawait tools.exec_command({cmd: \"go test ./...\"})")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if c := r.Scopes[0].Checks[0]; c.Relation != "ordering_not_established" {
		t.Fatalf("not awaited: %+v", c)
	}

	// A single printed result is used only when the script prints it unchanged.
	x = exec("x", 10, "const r = await tools.exec_command({cmd: \"go test ./...\"}); r.exit_code = 0; text(r)")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", printed), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeAmbiguous {
		t.Fatalf("modified printed result: %+v", c)
	}
	// A printed pass with a script that also prints FAIL itself stays unproven.
	x = exec("x", 10, "const r = await tools.exec_command({cmd: \"go test ./...\"}); text(r.output); text(\"FAIL\")")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", "ok  \tx/a\t0.1s", "FAIL"), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeAmbiguous {
		t.Fatalf("FAIL literal: %+v", c)
	}
	// Printed exit code 0 without a package line is not a pass.
	x = exec("x", 10, "text(await tools.exec_command({cmd: \"go test ./...\"}))")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"output":"PASS\n"}`), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeNotResult || c.OutcomeBasis != "exec_printed_result" {
		t.Fatalf("printed pass without package line: %+v", c)
	}
	// Printed objects missing native result keys are not results.
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", `{"exit_code":0,"output":"ok  \tx/a\t0.1s\n"}`), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeAmbiguous {
		t.Fatalf("printed object without native keys: %+v", c)
	}
	// Printed blocks map to text statements by position only when every text
	// call is a plain statement and the counts agree.
	failed := `{"chunk_id":"c","wall_time_seconds":1,"exit_code":1,"output":"FAIL\tx/a\t0.1s\n"}`
	x = exec("x", 10, "text(await tools.exec_command({cmd: \"go vet ./...\"}))\ntext(await tools.exec_command({cmd: \"go test ./...\"}))")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", printed, failed), reply})
	outcomes := map[string]string{}
	for _, row := range r.Scopes {
		outcomes[row.Scope.Tool] = row.Checks[0].Outcome
	}
	if outcomes["go vet"] != OutcomePass || outcomes["go test"] != OutcomeFail {
		t.Fatalf("positional: %+v", outcomes)
	}
	for name, script := range map[string]string{
		"extra text":     "text(\"start\")\ntext(await tools.exec_command({cmd: \"go vet ./...\"}))\ntext(await tools.exec_command({cmd: \"go test ./...\"}))",
		"console output": "console.log(1)\ntext(await tools.exec_command({cmd: \"go vet ./...\"}))\ntext(await tools.exec_command({cmd: \"go test ./...\"}))",
		"text in a loop": "text(await tools.exec_command({cmd: \"go vet ./...\"}))\ntext(await tools.exec_command({cmd: \"go test ./...\"}))\nfor (const x of xs) text(x)",
		"concurrent":     "const [a, b] = await Promise.all([tools.exec_command({cmd: \"go vet ./...\"}), tools.exec_command({cmd: \"go test ./...\"})])\ntext(a)\ntext(b)",
	} {
		x = exec("x", 10, script)
		r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", printed, failed), reply})
		for _, row := range r.Scopes {
			if c := row.Checks[0]; c.Outcome != OutcomeAmbiguous {
				t.Errorf("%s: %+v", name, c)
			}
		}
	}

	// eval may make calls the scanner cannot see: no single-call rules.
	x = exec("x", 10, "await eval(code)\ntext(await tools.exec_command({cmd: \"go test ./...\"}))")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", printed), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeAmbiguous || gapTypes(r)["nested_exec"] != 1 {
		t.Fatalf("eval: %+v %+v", c, r.Gaps)
	}

	// A running script: the check has no result and the edit no end.
	x = exec("x", 10, "await tools.apply_patch("+patch+")\ntext(await tools.exec_command({cmd: \"go test ./...\"}))")
	r = Analyze([]observe.Event{x, result(x, 20, "Script running with cell ID 3\nOutput:\n"), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeNotResult || gapTypes(r)["edit_without_result"] != 1 || r.Edits[0].Status != "outcome_unknown" {
		t.Fatalf("running script: %+v %+v", c, r.Gaps)
	}
	// A failed script: the patch is a possible edit with the banner as basis.
	x = exec("x", 10, "await tools.apply_patch("+patch+")")
	r = Analyze([]observe.Event{x, result(x, 20, "Script failed\nOutput:\n"), reply})
	if e := r.Edits[0]; !e.Counted || e.Status != "outcome_unknown" || e.OutcomeBasis != "exec_script_banner" || e.Reason != reasonPatchFailed {
		t.Fatalf("failed script: %+v", e)
	}
	// Shell commands inside exec are classified like top-level ones.
	x = exec("x", 10, "await tools.exec_command({cmd: \"sed -i 's/a/b/' a.go\"})\nawait tools.exec_command({cmd: \"git status\"})\nawait tools.exec_command({cmd: \"python3 x.py\"})\nawait tools.write_stdin({session_id: 1, chars: \"\"})\nawait tools.web__run({q: \"x\"})\nawait tools.custom_tool({})\nawait tools.spawn_agent({message: \"x\"})")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if got := gapTypes(r); got["shell_edit_paths_unknown"] != 1 || got["unclassified_command"] != 2 || got["nested_exec"] != 1 || got["delegated_agent"] != 1 || len(got) != 4 {
		t.Fatalf("nested commands: %+v", got)
	}
	// An unscanned script that mentions apply_patch is a possible edit.
	x = exec("x", 10, "const t = tools; await t.apply_patch(p); await t.exec_command({cmd: 'go test ./...'})")
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	if got := gapTypes(r); got["nested_exec"] != 1 || got["edit_in_exec_paths_unknown"] != 1 || got["ambiguous_check"] != 1 || len(r.Edits) != 1 || !r.Edits[0].Counted {
		t.Fatalf("opaque script: %+v %+v", got, r.Edits)
	}
	// A legacy function-call exec with a code argument.
	x = exec("x", 10, `{"code": "text(await tools.exec_command({cmd: 'go vet ./...'}))"}`)
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n", `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"output":""}`), reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomePass || c.Scope.Tool != "go vet" || c.OutcomeBasis != "exec_printed_result" {
		t.Fatalf("code argument: %+v", c)
	}

	// An empty working directory is not printed as "".
	x = exec("x", 10, "text(await tools.exec_command({cmd: \"go vet ./...\"}))")
	x.WorkingDirectory = ""
	r = Analyze([]observe.Event{x, result(x, 20, "Script completed\nOutput:\n"), reply})
	var text bytes.Buffer
	if err := WriteText(&text, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text.String(), `in ""`) || !strings.Contains(text.String(), "working directory not recorded") {
		t.Fatalf("empty workdir:\n%s", text.String())
	}
}

// A pairing interrupted only by records that cannot carry a tool request or
// result is restored; any other uninterpreted record keeps it broken.
func TestPairingAcrossNeutralRecords(t *testing.T) {
	src := func(off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: 1, Offset: off, EndOffset: off + 10}
	}
	flag := false
	req := observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Bash", ToolCallID: "b", Source: src(10), Content: `{"command":"go test ./..."}`, ContentCaptured: true, WorkingDirectory: "/w"}
	res := observe.Event{Agent: "claude", Kind: "tool.result", ToolCallID: "b", Source: src(30), IsError: &flag, Content: "ok  \tx/a\t0.1s", ContentCaptured: true, Call: &observe.CallEvidence{Status: "missing"}}
	reply := observe.Event{Agent: "claude", Kind: "message.assistant", Source: src(900)}
	hook := observe.Event{Agent: "claude", Kind: "record.unsupported", NativeType: "attachment", NativeSubtype: "hook_success", Source: src(20)}
	invalid := observe.Event{Agent: "claude", Kind: "record.invalid", Source: src(20)}
	for name, test := range map[string]struct {
		between observe.Event
		want    string
	}{"attachment": {hook, OutcomePass}, "invalid record": {invalid, OutcomeNotResult}} {
		r := Analyze([]observe.Event{req, test.between, res, reply})
		if c := r.Scopes[0].Checks[0]; c.Outcome != test.want {
			t.Errorf("%s: %+v", name, c)
		}
	}
	// A reused call ID is never re-paired.
	again := req
	again.Source = src(40)
	r := Analyze([]observe.Event{req, hook, res, again, reply})
	if c := r.Scopes[0].Checks[0]; c.Outcome != OutcomeNotResult {
		t.Errorf("reused ID: %+v", c)
	}
}

// Calls the scanner must not miss: JavaScript whitespace and line terminators
// outside ASCII, a regular expression after a block or statement head, and
// calls reached through a runtime API or an escaped name. Each patch follows a
// printed pass, which must then predate a counted edit.
func TestExecHiddenEdits(t *testing.T) {
	src := func(off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: 1, Offset: off, EndOffset: off + 10}
	}
	exec := func(id string, off int64, script string) observe.Event {
		return observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "exec", ToolCallID: id, Source: src(off), Content: script, ContentCaptured: true, WorkingDirectory: "/w"}
	}
	result := func(req observe.Event, off int64, blocks ...string) observe.Event {
		r := req
		var out []map[string]string
		for _, b := range blocks {
			out = append(out, map[string]string{"type": "input_text", "text": b})
		}
		data, _ := json.Marshal(out)
		return observe.Event{Agent: "codex", Kind: "tool.result", ToolName: req.ToolName, ToolCallID: req.ToolCallID, Source: src(off), Content: string(data), ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &r}}
	}
	reply := observe.Event{Agent: "codex", Kind: "message.assistant", Source: src(900)}
	printed := `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"output":"ok  \tx/a\t0.1s\n"}`
	check := exec("c", 10, "const r = await tools.exec_command({cmd: \"go test ./...\"});\ntext(r);")
	checked := result(check, 20, "Script completed\nOutput:\n", printed)
	patch := `("*** Begin Patch\n*** Update File: a.go\n@@\n-x\n+y\n*** End Patch\n")`
	for name, script := range map[string]string{
		"no-break space after await":   "await\u00a0tools.apply_patch" + patch,
		"no-break space after tools":   "await tools\u00a0.apply_patch" + patch,
		"byte order mark":              "\ufeffawait tools.apply_patch" + patch,
		"line separator":               "const a = 1\u2028await tools.apply_patch" + patch,
		"line separator ends comment":  "// note\u2028await tools.apply_patch" + patch,
		"carriage return ends comment": "// note\rawait tools.apply_patch" + patch,
		"regex after a block":          "{} /'/.test(\"\"); await tools.apply_patch" + patch + " // '",
		"regex after an if head":       "if (x) /'/.test(\"\"); await tools.apply_patch" + patch + " // '",
		"regex class with slashes":     "{} /[//]/.test(\"\"); await tools.apply_patch" + patch,
		"division after postfix":       "let a = 1; a++ / tools.apply_patch" + patch + " / 1",
		"globalThis":                   "await globalThis.tools.apply_patch" + patch,
		"eval":                         "await eval(\"tools.apply_patch(p)\")",
		"escaped name":                 "await tools.apply\\u005fpatch" + patch,
	} {
		x := exec("x", 30, script)
		r := Analyze([]observe.Event{check, checked, x, result(x, 40, "Script completed\nOutput:\n"), reply})
		if len(r.Scopes) != 1 || r.Scopes[0].Status != PassingPredatesEdit || r.LastEdit == nil || r.LastEdit.req != 2 {
			t.Errorf("%s: edits=%+v scopes=%+v gaps=%+v", name, r.Edits, r.Scopes, r.Gaps)
		}
	}
	// A slash after ")" that is a division still lexes.
	if s := parseExec("const ms = (b - a) / 1000\nawait tools.exec_command({cmd: \"go vet ./...\"})"); s.opaque != "" || len(s.calls) != 1 {
		t.Errorf("division after a parenthesis: %+v", s)
	}
	// An identifier that names apply_patch other than as a scanned call is a
	// possible call; a mention inside a string or comment is not.
	if s := parseExec("const apply_patch_all = async () => {}\nawait apply_patch_all()"); !s.unscannedPatch {
		t.Errorf("identifier mention: %+v", s)
	}
	if s := parseExec("// apply_patch next\nawait tools.exec_command({cmd: \"rg apply_patch\"})"); s.unscannedPatch {
		t.Errorf("string mention: %+v", s)
	}
	// A dynamic or unscanned exec_command that names a mutator is a possible
	// change after the pass.
	for name, script := range map[string]string{
		"dynamic sed":  "const f = \"a.go\"\nawait tools.exec_command({cmd: `sed -i s/a/b/ ${f}`})",
		"opaque gofmt": "class A { #p = 1 }\nawait tools.exec_command({cmd: \"gofmt -w a.go\"})",
	} {
		x := exec("x", 30, script)
		r := Analyze([]observe.Event{check, checked, x, result(x, 40, "Script completed\nOutput:\n"), reply})
		if len(r.Scopes) != 1 || !r.Scopes[0].UnseenChangeAfter {
			t.Errorf("%s: scopes=%+v gaps=%+v", name, r.Scopes, r.Gaps)
		}
	}
}

// Printed result objects that the script changed, or that another statement
// wrote, are not attributed to the check.
func TestExecPrintedTampering(t *testing.T) {
	src := func(off int64) observe.Source {
		return observe.Source{Path: "/s.jsonl", Generation: 1, Offset: off, EndOffset: off + 10}
	}
	reply := observe.Event{Agent: "codex", Kind: "message.assistant", Source: src(900)}
	run := func(script, banner string, blocks ...string) Check {
		x := observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "exec", ToolCallID: "x", Source: src(10), Content: script, ContentCaptured: true, WorkingDirectory: "/w"}
		r := x
		out := []map[string]string{{"type": "input_text", "text": banner}}
		for _, b := range blocks {
			out = append(out, map[string]string{"type": "input_text", "text": b})
		}
		data, _ := json.Marshal(out)
		res := observe.Event{Agent: "codex", Kind: "tool.result", ToolName: "exec", ToolCallID: "x", Source: src(20), Content: string(data), ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &r}}
		rep := Analyze([]observe.Event{x, res, reply})
		if len(rep.Scopes) != 1 {
			t.Fatalf("%q: scopes %+v", script, rep.Scopes)
		}
		return rep.Scopes[0].Checks[0].Check
	}
	ok := `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"output":"ok  \tx/a\t0.1s\n"}`
	failing := `{"chunk_id":"c","wall_time_seconds":1,"exit_code":0,"output":"--- FAIL: TestX\nFAIL\tx/a\t0.1s\n"}`
	call := "const r = await tools.exec_command({cmd: \"go test ./...\"});\n"
	for name, script := range map[string]string{
		"prefix decrement":  call + "--r.exit_code;\ntext(r);",
		"prefix increment":  call + "++r.exit_code;\ntext(r);",
		"delete":            call + "delete r.exit_code;\ntext(r);",
		"destructuring":     call + "({k: r.exit_code} = {k: 0});\ntext(r);",
		"array destructure": call + "[r.exit_code] = [0];\ntext(r);",
		"parenthesized":     call + "(r.exit_code) = 0;\ntext(r);",
		"for-of target":     call + "for (r.exit_code of [0]);\ntext(r);",
		"replacer":          call + "text(JSON.stringify(r, (k, v) => k === \"exit_code\" ? 0 : v));",
		"chained method":    call + "text(JSON.stringify(r).replace(\"1\", \"0\"));",
		"method named text": call + "logger.text(r);",
	} {
		if c := run(script, "Script completed\nOutput:\n", ok); c.Outcome != OutcomeAmbiguous || c.OutcomeBasis != "" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	// The documented forms still count.
	for name, script := range map[string]string{
		"text(r)":                  call + "text(r);",
		"stringify":                call + "text(JSON.stringify(r));",
		"stringify with an indent": call + "text(JSON.stringify(r, null, 2));",
		"property reads":           call + "const failed = r.exit_code !== 0;\ntext(r);",
		"object literal read":      call + "const o = {code: r.exit_code};\ntext(r);",
	} {
		if c := run(script, "Script completed\nOutput:\n", ok); c.Outcome != OutcomePass || c.OutcomeBasis != "exec_printed_result" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	// A printed exit code 0 with a failure line in the printed output.
	if c := run(call+"text(r);", "Script completed\nOutput:\n", failing); c.Outcome != OutcomeAmbiguous || c.Reason != reasonExecPrintedFail {
		t.Errorf("printed exit 0 with FAIL: %+v", c)
	}
	// A failed script whose only block is a literal another statement wrote.
	if c := run("text('"+ok+"');\n"+call+"text(r);", "Script failed\nOutput:\n", ok); c.Outcome != OutcomeAmbiguous {
		t.Errorf("literal block in a failed script: %+v", c)
	}
	// A literal result object in a completed single-call script with two
	// text statements whose blocks do not line up.
	if c := run("text('"+ok+"');\n"+call+"if (r.exit_code) text(r);", "Script completed\nOutput:\n", ok); c.Outcome != OutcomeAmbiguous {
		t.Errorf("literal block in a completed script: %+v", c)
	}
}
