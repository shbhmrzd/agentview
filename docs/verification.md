# Verify a coding session

From your project directory, list the session IDs recorded for this exact working directory. The first command uses metadata only. It never selects the newest file on your behalf.

```sh
agentview verify
agentview verify --include-content
agentview verify --agent codex --session SESSION_ID --include-content --json
```

- The first command searches the dashboard's Claude Code and Codex roots. Set `CLAUDE_CONFIG_DIR` or `CODEX_HOME` to change the defaults. For one provider use `--agent claude --dir /path/to/projects` or `--agent codex --dir /path/to/sessions`. Only an exact initial working directory match is considered. A checkout in another worktree is a different directory.
- Without content consent, `--json` prints a `verification_candidates` list with provider, parent session ID, file modification time in UTC and a count of skipped sources. File changes do not establish process liveness. IDs are local metadata. Keep them private.
- With `--include-content`, the command reads a unique matching parent and direct child candidates. Multiple matches require an exact session ID or an explicit file. Duplicate identities across workspaces require explicit files. Nested workers are not followed recursively. A recorded parent ID or Claude's subagent directory helps locate files. Only a matching launch and receipt can link a worker in the report.
- Discovery reads at most 256 KiB of metadata-bearing records per file and 64 MiB across roots. Inventory totals cover the entire provider roots. JSON separates excluded forks and other helpers (`excluded_forks` and `excluded_helpers`) from files without a usable identity or directory (`skipped` in a listing or `skipped_sources` in a summary). Use explicit paths for a different directory, a missing candidate, or a selected subset of a large family. No transcript paths are taken from another transcript.
- The default workspace output is the redacted [summary](#follow-delegated-work). To inspect a check, run the command with an explicit file as shown below. The detailed view can contain private paths and arguments.

A report describes the selected records. It cannot establish that the requested task is complete, that unrelated processes are idle or that the current checkout matches a historical result. No provider, Git, test runner or hosted CI service is invoked.

## Verify from inside the current agent

Run the matching command in the main agent's own shell, from the directory where its session started. It returns a redacted summary, including direct child candidates where available.

```sh
# In Codex
agentview verify --current --agent codex --include-content --summary --json
# In Claude Code
agentview verify --current --agent claude --include-content --summary --json
```

AgentView uses the session ID provided by [Codex](https://github.com/openai/codex/blob/main/codex-rs/exec-server/README.md) in `CODEX_THREAD_ID` or [Claude Code](https://code.claude.com/docs/en/env-vars) in `CLAUDE_CODE_SESSION_ID`. This is a local selector, not a process identity guarantee. Avoid using it in nested shells that may inherit another session's environment. Do not combine `--current` with `--session`, `--dir`, `--file` or `--related`. A missing ID or ambiguous match stops the check. In a separate terminal use `agentview verify` to list candidates and select a session yourself.

The command reads transcript content locally. The summary omits raw prompts, tool arguments, paths and session IDs. It can still contain work metadata such as test outcomes, counts and evidence locations. The running verification call may already appear in the history as pending work, which can leave the revision unknown.

## Inspect a single file

`agentview verify` answers one question about one Claude Code or Codex session file:

> After the last recorded supported edit before the anchor, which recognized checks ran, with what scope and outcome, and what could not be seen?

It reports recorded tool evidence. It does not decide whether the task is complete, whether an edit was relevant, or whether the agent's final message is accurate. Every established outcome names its basis, so weaker evidence is visible as such.

```sh
./bin/agentview verify --agent codex --file /path/to/rollout.jsonl --include-content
./bin/agentview verify --agent claude --file /path/to/session.jsonl --include-content --json
```

`--include-content` is required. Commands, their output and edited file paths are transcript content, which AgentView omits by default, so the default metadata-only mode cannot recognize any check or edit. Without the flag, the command exits with status 2 and explains why; it never prints an empty report. `--max-record-bytes` (default 1 MiB, up to 16 MiB) and `--scope` behave as they do for `inspect`. The file is read once through the same bounded, frozen reader and normalizer as `inspect`; the source is not modified.

Exit status: 0 when a report was printed, 1 when the source cannot be read, 2 for invalid arguments.

## Snapshot and analysis limits

By default each file is limited to 32 MiB and 50,000 normalized events. Reading stops with an error on either limit. A partial snapshot could otherwise miss the last edit. A file exactly at either limit is accepted.

The report supports up to 512 checks, 2,048 edits, 4,096 edit paths, 4,096 gaps and 128 scopes. The same broad check can contribute to multiple narrower scopes. The expanded report can include at most 2,048 check entries across all scopes. An individual shell or script input can contain up to 64 KiB, with at most 64 recognized calls per script. Each check scope is limited to 128 package, filter and environment entries combined and 8 KiB of combined scope keys. The same 8 KiB bound applies to the combined tool name, call ID and working directory on a record.

If analysis exceeds one of these budgets, the report highlights `analysis_limit` and withholds the check and edit rows. Empty rows in this case give no information about what ran. The script scanner treats more than 8,192 tokens or 64 nesting levels as unscannable and records a `nested_exec` gap.

### Long sessions

If the default byte limit stops a review, retry the **same selection** with `--large-summary`. It requires `--include-content` and produces only the redacted summary. It works with `--current`, workspace selection or explicit files:

```sh
agentview verify --current --agent codex --include-content --large-summary --json
agentview verify --agent claude --file parent.jsonl --related worker.jsonl \
  --include-content --large-summary
```

AgentView reads each frozen source from the beginning in batches of up to 4 MiB, retaining event order and source positions. It discards parent prose and bulky inspection output when the verifier does not need their contents. It keeps check output, edit inputs, launch evidence and worker replies for the same verification and handoff analysis. It never samples a tail, writes a transcript copy or changes the default limits for other commands.

Large mode accepts up to 256 MiB of input per source and 512 MiB combined. It still limits retained event content, paired request excerpts and return text to 32 MiB per source and 64 MiB for the report. Event metadata, decoder buffers and analysis allocations are additional memory. The 50,000 events per source, 100,000 events combined, 32 related sources, record and analysis limits still apply. A large volume of check output can therefore still exceed the budget.

Use stable, newline-terminated JSONL files. A detected source change, incomplete record, unresolved source identity, unrelated supplied worker, cancellation or exhausted budget stops the report. A missing answer from a linked worker remains visible as a handoff gap. File checks do not provide an atomic snapshot across live processes.

To reproduce the synthetic parent and two-worker benchmark on macOS or Linux:

```sh
go test -tags integration ./tests/integration -run '^$' -bench '^BenchmarkLargeVerification$' -benchtime=1x
```

The benchmark measures elapsed time and peak resident memory of the built CLI on 8 and 112 MiB of inspection output. It checks that a late passing rerun predates a still later edit, that the worker failure stays separate and that only the matching answer is reported as returned.

One run on an Apple M4 Pro took 0.56 s at 8 MiB (32.9 MiB peak RSS) and 7.11 s at 112 MiB (37.9 MiB peak RSS). These figures describe this synthetic workload, not a memory ceiling. Cancellation is checked between batches and records and before reporting; it does not interrupt an in-flight read or decode.

## Anchor

The anchor is the last recorded assistant message (`message.assistant`, or a Codex `agent.message`) in the file. If there is none, the anchor is the end of the source.

If a tool request follows that message, or is in the same record (a Claude text block and its `tool_use`), the message did not end the turn: it was a progress note, or the session ended mid-turn, was interrupted or is still running. The anchor is then the end of the source, and the report cites the last assistant message with the reason. This keeps trailing edits and checks visible.

Only tool requests before the anchor are analyzed as checks and edits. Some records are reported wherever they occur, including after the anchor: source diagnostics (such as a trailing partial record), records that were not interpreted (they may hide activity that would move the anchor), ignored record counts, and changes outside the agent's edit tools (`edited_text_file`, hook notices). An outside change after the anchor, for example a Stop hook that formats files after the reply, still marks the rows it follows as `unseen_change_after_latest`.

## Recognized checks

Only `go test`, `go build` and `go vet` are recognized. A check's outcome is established only for this shell form:

```
[cd DIR &&] [VAR=value ...] go test|build|vet ARGS [2>&1]
```

Everything else that runs a check is **ambiguous**, with the reason recorded. This includes:

- a pipe, `;`, `||`, a second `&&`, `$(…)`, backticks, a background `&`, a subshell or a heredoc;
- output redirection other than `2>&1`;
- a wrapper: `make`, `bash -c`, `sh -c`, `timeout`, `env`, `npm test`, or a script named like `test`, `check` or `ci`;
- a check inside a Codex `exec` script whose exit code was not recorded (see [Codex exec scripts](#codex-exec-scripts));
- shell expansion in an argument, `-C`, or `-args`;
- a flag under which the checks do not run, or run through another program: `-n`, `-c`, `-exec`, `-toolexec`, `-vettool`, and `go vet -json` (which exits 0 with findings);
- any go flag that is not on the documented list (filter flags below, plus flags that leave what runs unchanged, such as `-v`, `-race`, `-cover`, `-failfast`, `-timeout`, `-p`, `-json` for `go test`, `-count`, `-mod` and the build flags).

An ambiguous check is never counted as a pass. A trailing newline, a blank line, or a newline after `&&` adds no command.

Shell tools: Claude `Bash` (`command`), Codex `exec_command`/`shell` (`cmd` or `command`, optional `workdir`), and literal `exec_command` calls inside Codex `exec` scripts. The working directory is the Codex `workdir`, otherwise the record's working directory, with a leading `cd` resolved against it.

### Outcomes

| Outcome | Meaning |
|---|---|
| `pass` | Codex recorded exit code 0, Claude recorded `is_error: false`, or an `exec` script printed a result object with exit code 0 |
| `pass_cached` | A pass in which `go test` reported `(cached)`. It is a real pass, labelled |
| `fail` | Non-zero recorded or printed exit code, Claude `is_error: true`, or a go failure line printed by a single-call `exec` script |
| `ran_no_tests` | Exit 0, but every package reported `[no test files]` or `[no tests to run]`, or `go test -list` ran. This is never a pass |
| `ambiguous` | Recognized check whose outcome is not attributable to it (see above) |
| `not_a_result` | No result before the anchor, a Claude `run_in_background` launch, an interruption, permission denial, timeout or manual backgrounding notice, no `is_error` flag, no recorded exit code, or a successful `go test` whose output has no package result line (`ok`, `?` or `FAIL`) |

A `go test` pass needs a package line with an elapsed time or cache marker, such as `ok example/pkg 0.2s`. A failure marker or a truncation notice contradicts an apparent success and keeps the outcome ambiguous. With `go test -json`, the package lines are read from the events' `Output` fields.

Every check with an outcome carries its basis:

| Basis | Evidence | Strength |
|---|---|---|
| `recorded_process_exit` | Exit code in the native result envelope | Strongest |
| `native_is_error` | Codex native error flag without an exit code | |
| `claude_is_error` | Claude `is_error` flag | Weaker than an exit code |
| `exec_printed_result` | A result object that an `exec` script printed (below) | Weaker: the script wrote it |
| `go_output_fail_line` | A go failure line in a single-call `exec` script's printed output; only ever `fail` | Weaker: no exit code |

### Scope

A scope is (tool, normalized working directory, package patterns, filter flags `-run`/`-skip`/`-short`/`-tags`/`-count`/`-list`, and any `VAR=value` prefixes). The test binary spelling (`-test.run`, `-test.short`, …) and flags carried in a `GOFLAGS=` prefix count as the same filters. Unrecognized and no-run flags are kept in the scope too, so such a check never matches a plain run. A check is narrow if it has a filter flag or names anything other than `./...`. Checks match only when their normalized scopes are identical.

Detailed single-file reports surface `scope_transitions` when a failed `go test ./...` is followed by a passing selected package or recognized test filter in the same recorded directory and environment. The report cites the result positions. It records the first focused pass and, when observed, an uncached pass at the original scope on the next wider attempt. Count-only changes, overlapping pairs, nested scripts and transitions across a new user message or context gap do not establish this sequence. A filter may still match every test. Use the usual scope rows to check later failures and edit timing. The sequence alone establishes neither motive nor an actual reduction in executed tests.

A passing `./...` check can appear in a narrower row as context when its tool, environment and directory agree. It cannot establish that the runner selected a particular test or visited a nested module. Only a matching scope can supersede a previous failure. Sequential calls in the same script are ordered only when the script uses direct, awaited calls in a known order.

For Codex, an explicit `workdir` takes precedence. The implicit directory follows the session and turn records. A turn ending, interruption, compaction or working directory change clears that evidence until the next supported context. Claude checks use the directory on the request itself.

## Codex exec scripts

Codex runs most work through the `exec` tool: a JavaScript script that calls tools as `tools.<name>(...)` and prints values with `text(...)`. AgentView reads these calls with a small, conservative scanner. It is not a JavaScript engine and never runs the script.

A script is not interpreted at all (one `nested_exec` gap; a check mentioned anywhere in it is ambiguous, a mention of `apply_patch` is a possible edit with unknown paths, and a mention of a command that can modify files is a `shell_edit_paths_unknown` gap) when the scanner cannot tokenize it or when `tools` is used other than as `tools.<name>(...)`, for example aliased or indexed. The scanner cannot tokenize unterminated literals, escapes outside strings (including `\u` escapes in names), private names, decorators, non-ASCII characters outside literals that are neither JavaScript whitespace nor identifier letters, and a `/` after `)` or `}` that could start a regular expression whose text (a quote, backtick, slash, backslash or bracket) would lex differently as code. Non-ASCII whitespace (no-break space, byte order mark and others) separates tokens; U+2028, U+2029 and a lone CR end lines and line comments. Mentions are found after decoding `\x` and `\u` escapes.

**Literal and unconditional calls.** A call is interpreted only when both hold:

- Its argument is a literal: a string (`"…"`, `'…'`, or a template literal without `${`) or an object literal whose keys are names or strings and whose values are literals or arrays of literals. Escapes (`\n`, `\"`, `\\`, `\xHH`, `\u…`, line continuations) are decoded; a legacy octal escape or a lone surrogate makes the value dynamic.
- It is unconditional: it is in a top-level statement before the first top-level control keyword (`if`, `for`, `while`, `switch`, `try`, `return`, `throw`, …), outside any block, function body, object or template substitution, and its statement contains no `?`, `?.`, `&&`, `||`, `??`, `=>`, `function` or `class`. Calls inside `Promise.all([…])` qualify; calls inside loops, conditionals, callbacks and helper functions do not.

Any other call is dynamic. A script that uses `eval`, `Function`, `require`, `import`, `globalThis`, `process`, `this`, timers or similar runtime APIs gets a `nested_exec` gap for calls those may make; if it also mentions `apply_patch` anywhere, it is a possible edit with unknown paths. In any script, an identifier that names `apply_patch` other than as a scanned `tools.apply_patch(...)` call is a possible edit with unknown paths too.

| Call inside exec | Interpretation |
|---|---|
| `exec_command` with literal `cmd` or `command` (and `workdir`, if any) | Classified like a top-level shell command, with the literal `workdir` or the record's working directory: check, read-only (ignored), mutator (`shell_edit_paths_unknown`) or unclassified (`unclassified_command`) |
| `exec_command`, dynamic | `nested_exec` gap; a check named in its argument is an ambiguous check scoped `exec script`, and a command that can modify files named in it is a `shell_edit_paths_unknown` gap |
| `apply_patch` with a literal patch starting `*** Begin Patch`, as a string or as the `input` or `patch` key of an object literal | A counted possible edit with the patch's paths |
| `apply_patch`, dynamic or not a literal patch | A counted possible edit with unknown paths and an `edit_in_exec_paths_unknown` gap |
| `write_stdin` | `unclassified_command` gap |
| `spawn_agent`, `send_message`, `followup_task`, `send_input`, `resume_agent` | `delegated_agent` gap |
| `web__run`, `clock__curr_time`, `view_image`, `update_plan`, goal tools, `update_running_summary`, `wait_agent`, `list_agents`, `close_agent` | Ignored: they cannot edit files or run checks |
| `mcp__…` whose action name has a read verb (`get`, `list`, `read`, `search`, `fetch`, `find`, `query`, `view`, `describe`, `lookup`, `show`) and no write verb | Ignored |
| Any other tool | `nested_exec` gap |

**Edit outcomes.** The nested `apply_patch` result is not recorded; only the native script banner (block 0 of the result) is. `Script completed` and `Script failed` (or `Script terminated`, read as failed) both leave the edit `outcome_unknown` (counted), with basis `exec_script_banner` and the reason. A script that is still running (`Script running …`), has no result, or has an unrecognized envelope is handled like an edit without a result: an `edit_without_result` gap, and no later check is ordered after it. A command that can modify files in such a script may also run at any point up to the anchor.

**Check outcomes.** A recognized check in strict form inside exec gets an outcome only from values the script printed. Printed blocks are the result blocks after the banner. They are written by the script, so they are weaker evidence than a native envelope, and printed text alone never establishes a pass.

1. No result before the anchor, or the script is still running: `not_a_result`. An unrecognized envelope: `ambiguous`.
2. A printed result object has `chunk_id`, `wall_time_seconds`, an `output` string, and an integer `exit_code`, or a `session_id` (still running). It is attributed to the check only when the script completed and prints the call's result unchanged, as `text(await tools.exec_command(…))`, or as `text(r)`, `text(JSON.stringify(r))` or `text(JSON.stringify(r, null, <number>))` of the variable it was assigned to, where `text` is a plain function (not a method such as `logger.text`) and `r` is otherwise only read through properties (no spread, property write, `++`, `--`, `delete`, destructuring or for-in/of target, or passing `r` elsewhere), and either:
   - the script has exactly one tool call and one `text` statement, uses no runtime API, and printed exactly one such object; or
   - the script is straight-line (below), calls `text` only in plain top-level `text(…)` statements, uses no other output function (`console`, `image`, a `.text(…)` method, …), and printed exactly one block per `text` statement: the check's object is the block at its statement's position.

   An exit code is then read like a recorded one (basis `exec_printed_result`), including the `ok <package>` line requirement, `[no test files]`, `(cached)` and `-json`. A printed exit code 0 whose printed output has a go failure line is `ambiguous`. A `session_id` without an exit code is `not_a_result` (“still running when printed; exit code not recorded”); the exit code arrives later through `write_stdin` polling, which is not linked.
3. Otherwise, in a single-call script without a runtime API and without a string literal containing `FAIL`, printed output with a go failure line (`--- FAIL:`, `FAIL\t<pkg>`, `FAIL <pkg>`, or a final `FAIL` line without any `ok` line) is `fail` with basis `go_output_fail_line`.
4. Otherwise: `ambiguous` (“nested in exec; exit code not recorded”).

**Ordering inside a script.** Everything in one exec call shares the exec request's position. An edit and a check in the same script are concurrent (`ordering_not_established`), unless the script is straight-line: every call is unconditional, awaited, alone in its statement, and the script does not use `Promise` or a runtime API. Then textual order is run order. A check before an edit in a straight-line script predates it; a check after it follows it.

## Supported edits

- Claude `Edit`, `Write`, `MultiEdit` (`file_path`) and `NotebookEdit` (`notebook_path`).
- Codex `apply_patch` headers `*** Add File:`, `*** Update File:`, `*** Delete File:` and `*** Move to:`, top-level or inside an `exec` script (above).

Edit outcomes and their basis:

| Status | Basis | Recorded as |
|---|---|---|
| `tool_success` | `recorded_process_exit`, `native_is_error` | Codex `apply_patch` exit code 0 or `is_error: false` |
| `tool_success` | `claude_is_error` | Claude `is_error: false` |
| `tool_success` | `claude_tool_use_result` | A Claude result without `is_error` whose record-level `toolUseResult` is an object with a non-empty `filePath`, in a record with exactly one tool result. Successful Claude edits are recorded this way |
| `failed` | as above | A recorded error: listed, not counted |
| `outcome_unknown` | `exec_script_banner` | `apply_patch` inside `exec` |
| `outcome_unknown` | none | No result, or no usable flag (for example a Claude result in a record with several tool results) |

An edit with an unknown outcome counts as a possible edit and is labelled. An edit request with no recorded result is also an `edit_without_result` gap: it may have completed at any point before the anchor, so no later check is ordered after it.

A result must have a unique request and result for the same call ID in its session and source generation. Reusing an ID later in the snapshot invalidates the earlier match. Requests and results are paired by the normalizer, which stops pairing at any record it does not interpret. A record that cannot carry a tool request or result (an ignored record type below, or any Claude attachment, such as a hook notice) does not hide one, so `verify` pairs a request and a result across such records when their call ID occurs exactly once each in the source.

Every counted edit makes earlier checks out of date. Shell commands that can modify files, changes outside the agent's edit tools and Claude hook notices are gaps, not counted edits: they do not change a row's status, but a row whose latest check may be followed by one is marked `unseen_change_after_latest` (text: “a possible file change follows the latest check”), and that gap is highlighted. A change may follow the check when it was requested at or after the check's request, or when its result was recorded at or after it (the two overlapped). Without a result, or inside an `exec` script that was still running or has an unrecognized envelope, the change may have happened at any point up to the anchor. Paths only annotate a row and lower its rank:

- `non_code_path`: every later edit touched documentation (`.md`, `.txt`, `.rst`, `.adoc`).
- `outside_checked_workdir` or `outside_checked_packages`: every later edit lies outside the check's directory or packages. Dependencies, embeds and test data can still make such an edit relevant.

## Ordering

Records are ordered by source generation and byte offset. If a check and an edit were each requested before the other's result was recorded (for example, in one assistant message), their order is not established. The check counts as not after the edit. When the check has an established outcome, a `concurrent_ordering` gap is reported; an ambiguous or not-a-result check already has its own gap.

## Per-scope status

| Status | Meaning |
|---|---|
| `passing_after_last_edit` | The latest established check in this scope passed after the last counted edit |
| `passing_no_edit_recorded` | A passing check was recorded without a supported edit to compare it against |
| `failing_latest` | The latest established check failed after the last counted edit |
| `passing_predates_edit` | The latest established check passed, but a counted edit followed it |
| `failing_predates_edit_no_rerun` | The latest established check failed, a counted edit followed, and there was no rerun |
| `ran_no_tests` | The latest established check ran no tests |
| `only_ambiguous` | Only ambiguous or not-a-result checks were recorded |

`no_check_after_last_edit` is set when a counted edit exists and no check with an established outcome follows it in any scope.

Rows keep their history. An earlier check followed by an edit and then a matching check is shown with `later_matching_check_recorded`. Rows are sorted by status: failures first, then out-of-date passes, and then the rest. Annotated rows sort lower within a status.

## Evidence gaps

Gaps are grouped by type with counts and the byte ranges of their records. Gaps from the last counted edit to the anchor are highlighted (all gaps when no edit is recorded), as are possible changes that may have happened after it or that mark a row; the rest are counted.

| Type | Recorded when |
|---|---|
| `analysis_limit` | Analysis exceeded a work or output budget and reports no check or edit conclusions |
| `ambiguous_check` | A recognized check's outcome is not established |
| `not_a_check_result` | A check request has no usable result |
| `nested_exec` | A Codex `exec` script call is not interpreted: a dynamic argument or control flow, an unknown tool, a runtime API, or a script the scanner cannot read |
| `shell_edit_paths_unknown` | A shell command can modify files: `sed -i`, `perl -i`, `tee`, `>`/`>>`, `mv`, `cp`, `rm`, `find -delete`, `git checkout/restore/reset/stash/apply/switch/clean/rm/mv`, `gofmt -w`, `go generate`, `go mod tidy`, `apply_patch`; or such a command is named in `exec` text that is not interpreted |
| `edit_in_exec_paths_unknown` | `apply_patch` inside `exec` without a literal patch; it is also a counted possible edit with unknown paths |
| `external_file_change` | A Claude `edited_text_file` attachment: a file the agent had read was changed outside its edit tools (by the user, a formatter or a hook). The detail is the file path |
| `unclassified_command` | A shell command is not on the read-only allowlist, or a Codex `write_stdin` call |
| `concurrent_ordering` | A check with an established outcome and an edit overlap |
| `edit_without_result` | A supported edit request has no recorded result |
| `delegated_agent` | A Claude `Task`/`Agent` or Codex `spawn_agent` call; the child's work is in another source |
| `partial_record`, `oversized_record`, `uninterpreted_record` | Records that were not fully interpreted. The detail names the native type (and Claude attachment subtype) |
| `source_generation_change` | The source was replaced, truncated or rewritten while being read |
| `metadata_only_input` | Tool payloads were not captured |

Read-only allowlist (ignored): `git status`, `git diff`, `git log`, `git show` (without `--output` or `--ext-diff`), `ls`, `cat`, `rg` (without `--pre` or `--pre-glob`), `grep`, `sed -n` with print-only scripts such as `1,20p`, `$p` or `/re/p` (a script with `w`, `e`, `s///w` or anything else is unclassified), `head`, `tail`, `wc`, `find` without `-delete` or `-exec`, `pwd`, `cd`, `echo` and `true`, without output redirection (except to `/dev/null`).

Context compactions are listed separately. They do not change any status.

### Ignored record types

Native record types that cannot carry a command or an edit are counted in `ignored_record_types` (`{type: count}`) and in one text line, never as gaps. The list is fixed; every other unsupported record stays an `uninterpreted_record` gap.

- Claude Code: `mode`, `relocated`, `file-history-delta`, `file-history-snapshot`, `api-request-route`, `pr-link`, `denial-counts`, `isolation-latch`.
- Claude Code attachments (`attachment:<attachment.type>`): reminders (`total_tokens_reminder`, `silent_turn_reminder`, `batching_reminder_sent`, `critical_system_reminder`, `ultra_effort_enter`, `plan_mode`, `auto_mode`), context and settings (`environment`, `session_context`, `date`, `date_change`, `model`, `instructions`, `sandbox_instructions`, `credential_org`, `command_permissions`, `thinking_drop`, `goal_status`), listings (`skill_listing`, `invoked_skills`, `dynamic_skill`, `deferred_tools_record`, `deferred_tools_delta`, `mcp_instructions_delta`, `agent_listing_delta`) and attached file contents (`file`, `directory`, `compact_file_reference`, `at_mention_reference`).
- Codex: `event_msg:thread_settings_applied`, `event_msg:raw_response_completed`, `event_msg:thread_goal_updated`, `world_state`, `response_item:additional_tools`, `response_item:web_search_call`, `response_item:configuration_update`.

Claude Code agent names and AI-generated titles are handled by the adapter and do not add to the ignored record count.

A `thread_settings_applied` record is ignored only when its `cwd` is absent or equals the source's working directory. Otherwise checks without a `workdir` may run elsewhere than reported, so it stays an `uninterpreted_record` gap (“working directory changed”).

Attachments that record a command or outside work stay gaps: hook notices (`hook_*`, such as `hook_success`, `hook_cancelled` and `hook_additional_context`: a hook command ran and could modify files, so they also mark rows like other possible changes), `queued_command` (it can carry a queued shell command), `task_status`, `plugin_note` and `remote_session_change`.

## Output

The text output is compact and grouped: anchor, last supported edit, per-scope rows with history, edits that failed or have an unknown outcome, ignored record types, compactions, gaps and limits. Commands and paths are quoted, so transcript bytes cannot inject terminal controls. A scope without a recorded working directory says so instead of printing an empty path. The source is cited by its absolute path.

`--json` prints a versioned report (`schema_version: 1`, snake_case fields) with `anchor`, `last_edit`, `no_check_after_last_edit`, `scopes`, `edits`, `gaps`, `context_compactions`, `ignored_record_types` and `limits`. Checks and edits carry `outcome_basis` and, where useful, a `reason`. Every check, edit, gap and the anchor cite a source path, generation and byte range (`offset`, `end_offset`). These are positions, not stable IDs. Reasoning records are never included.

## Limits

- Unsupported edits and commands are not visible.
- Each detailed report covers one source. A launch adds a `delegated_agent` gap. The group summary shows the child's evidence separately.
- Only Go checks are recognized. pytest, cargo, npm and make are not interpreted; make, npm test and test-named scripts appear as ambiguous.
- The shell tokenizer is deliberately conservative. Some harmless commands are reported as unclassified gaps.
- Codex `exec` scripts are read by a conservative scanner, not executed. Calls in loops, conditionals, callbacks and helpers are not interpreted. Nested results are recorded only as values the script printed, which are weaker evidence than a native result; a result printed while still running, or polled later through `write_stdin` or `wait`, is not linked.
- Edits inside `exec` never have a recorded outcome; they count as possible edits.
- MCP tools inside `exec` are judged by their action name only.
- Runner summary lines behind a pipe are not interpreted in this version.
- The examples under [testdata/verify](../testdata/verify) are synthetic. They are not captures of real sessions.

## Follow delegated work

Use `--summary` for a view that omits paths, prompts, IDs, arguments and raw output. A repeatable `--related` adds another source and selects this summary automatically. Prefix a different provider's path with `claude:` or `codex:`.

```sh
agentview verify --agent codex --include-content \
  --file tests/browser/fixtures/timeline/rollout-cart.jsonl \
  --related tests/browser/fixtures/timeline/rollout-pricing.jsonl \
  --related tests/browser/fixtures/timeline/rollout-tests.jsonl
```

In this example the pricing answer returned. The tests worker has a launch acknowledgement and a recorded failure in its own transcript. A matching return to the parent is missing. The parent's later focused rerun has a different result. Inspect any individual file without `--related` or `--summary` for commands and byte ranges.

Parent event numbers and related source numbers start at one. The latter follow flag order. Direct children need native identity and launch evidence. A matching answer must be visible on both sides to count as returned. A return alone cannot establish that the parent used the answer. Gaps, duplicate identities, forks and incomplete answers can leave links unconfirmed. Explicitly supplied cross-provider sources remain independent.

Summary JSON has `kind` set to `verification_summary`, `schema_version` 1 and separate `parent`, `related` and `delegations` fields. Each scope shows its latest established attempt or its last inconclusive attempt. A later unresolved attempt or possible external change is flagged separately. The gap counts on a source reflect its independent coverage. The `follow_ups` list suggests where to look next. Only known labels, counts, evidence positions and outcomes are included. The summary is still private work metadata.

Use at most 32 related regular files, 64 MiB and 100,000 events combined. Duplicate files and failed reads stop the report. Each source is a separate snapshot. There is no common clock or atomic snapshot across agents.

### Compare recorded commits

For a linked child, the summary includes a revision comparison on the displayed check. Open its `revision` in JSON for the reason and available byte offsets. A matching commit never updates the parent's check history.

- `same_revision` requires matching full Git object IDs, an explicit matching working directory, clean recorded status immediately before and after a supported direct child Go test, and a matching final status in the parent.
- `different_revision` means the parent's recorded commit differs from the child's stable commit. The file contents might still be identical.
- `unknown` covers missing evidence, dirty or changing workspaces, different directories, overlapping calls, indirect tests and unsupported formats.

The supported status command is `git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none`. AgentView only reads existing records. It never invokes Git or runs a test. Matching observations cannot exclude temporary changes, ignored files or environment differences.
