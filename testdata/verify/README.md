# Checks after last edit fixtures

Hand-authored, synthetic Claude Code and Codex records for `agentview verify`. Session identities, paths, commands and outputs are fictional; nothing here was captured from a real session or is ever executed. Record shapes follow `testdata/codex.synthetic.jsonl`, `testdata/debugging-demo` and `testdata/native-shapes`.

File names start with the acceptance case they cover (`a1_*` to `a17_*`), or name the rule they pin (for example `trailing_activity_*`, `go_flags_no_run`, `unpaired_edit`, `exec_*` for Codex exec scripts, `claude_edit_tool_use_result`, `inert_records_*`). `golden/` holds representative text and JSON reports for the public output contract; regenerate them with `go test ./internal/verify -update` and review the diff. `a17_missing_result.jsonl` deliberately ends with an incomplete record without a newline.
