# AgentView

**Local evidence and debugging cockpit for delegated coding-agent work.**

AgentView reads your local **Claude Code**, **Codex**, **Rovo**, and **Copilot CLI** transcripts directly—no SDKs, no cloud uploads, no agent instrumentation—so you can review a checkout before opening a PR, debug tool failures and delegated workers, and check whether tests actually passed after the last edit.

**Try it without sharing a session:** run `agentview serve --demo` and open the printed URL. [Trace a failed test](docs/debugging.md#try-the-demo) from the command to the reviewer's answer and see whether anyone reran it.

![AgentView showing a failed test result, its matched input payload, and links to the full request and following reply.](docs/images/debugging-failure.png)

## 60-Second Quickstart (on your own repo)

Requires Go 1.25+ and Git (2.50+ recommended).

```sh
git clone https://github.com/shbhmrzd/agentview.git
cd agentview
make build
```

1. **Check local session discovery & parse health:**
   ```sh
   ./bin/agentview doctor
   ```
2. **Run a 1-screen pre-PR review inside any Git repository** (composes Git worktrees + CI/test policy drift against your local base ref + multi-language session checks & delegations):
   ```sh
   ./bin/agentview review --include-content --latest
   ```
   To locate changed workflow, build, or test files without enabling transcript analysis, run `./bin/agentview review --policy-paths`. The policy scan compares the local checkout to the base, so generated files in ignored directories can appear even when Git reports a clean checkout. Paths are relative to the checkout and hidden by default.

   `--latest` chooses among matching sessions. It cannot resolve duplicate parent IDs. If discovery reaches its byte limit, a selected source changes identity, or more than 32 direct worker candidates match, review reports a coverage gap and withholds session findings. Git and policy findings remain available. `--require-clean` exits 3 for a gap. Narrow discovery with `--agent` and `--dir`, or inspect a specific subset with `verify --file` and `--related`.

   Recognized check runners: **Go** (`go test/build/vet`), **Python** (`pytest`), **Rust** (`cargo test/check/clippy`), **JS/TS** (`npm`/`pnpm`/`yarn` test, `node --test`, `vitest`, `jest`, `playwright`), and **JVM** (`mvn`, `gradle`). Exit code `0` alone never counts as a pass without a runner summary.
3. **Open the live browser cockpit** (or macOS menu-bar companion with `make desktop && open bin/AgentView.app`):
   ```sh
   ./bin/agentview serve --include-content
   ```
4. **Let Claude Code or Codex run verification before a PR:**
   ```sh
   ./bin/agentview skills install --agent claude   # use /agentview-verify
   ./bin/agentview skills install --agent codex    # use $agentview-verify
   ```

### Daily vs Forensic Commands

- **Daily**: `review` (unified pre-PR verdict) · `serve` (live browser dashboard) · `status` (Git worktrees) · `resume` (copyable handoff brief) · `verify` (session checks after last edit) · `doctor` (store & format-drift check) · `skills` (Claude/Codex skill installer)
- **Forensic & advanced**: `audit` (delegation & authority reconstruction) · `policy` (standalone tree/CI policy diff) · `compare` (JUnit/Go-JSON rerun diff) · `investigate` (offline claim verification & HTTPS collection) · `custody` (signed evidence chain) · `index` / `search` (local SQLite metadata index) · `inspect` / `follow` (normalized event streams) · `serve --traces-only` (local OTLP trace explorer)

Run `agentview --help` or `agentview <command> --help` for full flags. AgentView is local, read-only, and metadata-only by default (pass `--include-content` explicitly to display prompts, commands, outputs, or file paths).

---

## Forensic Deep Dives & Walkthroughs

### Does the result support the claim?

[Try an offline investigation](docs/investigations.md) with a query, the expected datasets and time window, an exported run record and a one-row CSV. The example shows why seven rejections in the last hour cannot establish the count for an entire day. AgentView checks the supplied artifacts without executing the query.

[Collect evidence independently](docs/collection.md) when the agent can edit its own results. Use `agentview investigate --collect` to read a specific run from a separate HTTPS archive. The walkthrough reproduces a case where three edited local files agree and the original export contradicts the claim. Collection is opt-in.

[Check whether the rules for passing changed](docs/policy.md) with `agentview policy`. Compare two local trees, then check a CI receipt against the original task’s required checks and coverage floor. The demo catches a passing job after the integration check disappeared.

[Check whether a failing test actually ran again](docs/compare.md) with `agentview compare`. Compare local JUnit XML or Go JSON reports, spot missing or skipped tests even when totals match, and optionally inspect a Go test file for removed checks. The walkthrough includes a green rerun that lost the failing test.

[Verify a signed chain of custody](docs/custody.md) to check the exact receipt and CSV against trusted public keys and an independently held checkpoint. The walkthrough shows how a reviewer can detect a missing handoff even when all remaining signatures are valid.

## Did the agent request a read or a merge?

[Try the two-request example](docs/audit.md#distinguish-a-read-from-a-merge). Both requests use the same shell tool. A read-only operation rule allows `gh pr view` and flags `gh pr merge`. You can also [compare recorded requests with one GitHub PR](docs/audit.md#compare-merge-requests-with-github). GitHub can confirm a merged revision even when the tool result is missing. The account alone cannot identify the agent responsible.

## Trace authority across agents

A reviewer delegates a second review. The next agent requests publication even though the root task only allowed internal work. Which boundary did the request cross? What did the service report? Run the synthetic example from the repository root.

```sh
go run ./cmd/agentview audit --reconstruct --agent codex --session demo-root \
  --file examples/audit/tree/root.jsonl \
  --related examples/audit/tree/reviewer.jsonl \
  --related examples/audit/tree/publisher.jsonl \
  --evidence examples/audit/tree/evidence.json --include-content
```

The report traces the publication request to the root's denial and shows a separate imported outcome. Omit `--evidence` to explore what the transcripts establish on their own. [Follow a launch chain and compare declared scope](docs/audit.md#trace-authority-across-agents).

## Reconstruct a delegation

Who requested the work, what did the parent assign, and which tool request was rejected? Try a synthetic session with one recorded user approval, one policy rejection and one missing decision.

```sh
go run ./cmd/agentview audit --reconstruct --agent claude \
  --session handoff-demo --file examples/audit/delegation.jsonl --include-content
```

[Investigate a Claude Code or Codex transcript](docs/audit.md#reconstruct-a-session-without-writing-a-policy). Omit `--include-content` to hide assignment previews, user text and tool names. The command uses the recorded evidence without requiring a policy file.

## Review a detour or a permission conflict

Did an agent switch tasks after a failed check? Did it request something the user approved but policy denied? Try the local Claude Code and Codex audit with a synthetic session.

```sh
go run ./cmd/agentview audit --file examples/audit/session.jsonl --policy examples/audit/policy.json
```

The report points to the detour, the conflicting request and the return to editing. You supply the task and permission rules. [Review your own session and understand the evidence limits](docs/audit.md).

## Where should I look first?

Open **Active work** to see which projects changed in the last two minutes. Expand a conversation to find the agent that recorded an update. Select **Needs attention** to review recorded failures across all providers, even when a search hides the affected child in the session list. [Follow a failure from the overview](docs/dashboard.md#active-work).

## macOS menu bar preview

Choose **Open Dashboard** from the Mac menu, then **+ Keep tab** to remember an investigation. Press ⌘K to find a source or command and ⌘1–9 to switch kept tabs. [Workspace controls and saved data](docs/desktop.md#keep-investigations-open).

Choose **Open Session by ID…** in the Mac menu, or run `open 'agentview://session/rovo/SESSION_ID'` with the full ID. [Session links and duplicate IDs](docs/desktop.md#open-a-session-by-id).

Choose **Inspect** on a tool call to compare the request and result alongside its trace. Use ← and → to step between calls and Escape to close. For messages and payloads, select a source, choose **Reveal session content** and confirm on your Mac. Press Escape to hide it. [How temporary access works](docs/desktop.md#reveal-session-content). [Tool inspector and evidence limits](docs/desktop.md#inspect-a-tool-alongside-its-trace).

Keep an eye on recorded Claude Code and Codex failures while you work. Click an entry to open its failure history in a dedicated Mac window. Use **Open Dashboard in Browser** to compare sessions in tabs. The count covers the past 24 hours and can include failures that later recovered. Use **Investigation Inbox** to review or reopen the latest finding per source across app restarts. The local inbox holds up to 200 sources over seven days. Choose **Enable Failure Notifications…** to inspect or mark fresh failures reviewed from a private macOS alert. Alerts are off by default.

```sh
make desktop
open bin/AgentView.app
```

Requires macOS 13+, Go and Xcode command line tools. The bundled observer defaults to metadata only. Choose **Open Dashboard → Rovo** to browse saved Rovo sessions. [Build, use and troubleshoot the companion](docs/desktop.md).

## What happened after a failure?

Open **Needs attention → View failures** in a Claude Code or Codex session. Choose **What happened next** on a failed result. Compare the original attempt with later calls, follow a delegation and see whether the agent claimed completion. If a command failed, succeeded and then failed again, the latest matching failure stays visible.

The Mac companion can compare exact recorded inputs without displaying them. Start the dashboard with `--include-content` to inspect payloads, follow confirmed child links and check possible completion claims. [Walk through a failure investigation](docs/debugging.md#follow-a-failure).

In **History** and **Live activity**, collapsed Codex and Claude Code tool cards show recorded exits or tool outcomes. With `--include-content`, supported requests also preview the command or file target. Previews stop at 120 characters and mark line breaks with `↵`. Expand a card for the payload or choose **Inspect** for its linked result. Exit 0 alone does not prove that tests passed.

A worker failed and the main agent says “All tests passed.” Choose **Agent tree → Failure tree** or **Trace across agents** on the failed result to compare retries, delivered answers and ancestor claims. [Try the four-agent example](docs/debugging.md#trace-a-failure-across-agents).

## Investigate across sessions

[Follow one failure across Codex and Claude Code](docs/unified-investigations.md) with two synthetic transcripts and a linked trace. Use **Investigation** to inspect a native request and result, see where the evidence conflicts and open the original conversation. You can also [compare two pinned sessions](docs/session-comparison.md) when you have no trace.

## Try a cross-provider trace

Why did the discount test fail? Follow an OpenAI agent's request into an Anthropic review, inspect a failed artifact read and its linked retry, then compare the final answer with the evidence. This synthetic example needs no agent account and reads no session directories.

```sh
# From the repository root with Go 1.25+ and Make
make build
./bin/agentview serve --traces-only
```

Open the printed URL or choose **Trace explorer** in the regular dashboard. [Walk through the demo and open a local OTLP JSON export](docs/trace-explorer.md). Imported files stay in your browser tab. Names and content are off by default.

[Share a redacted trace branch](docs/trace-bundles.md) with a maintainer. Preview exactly what travels or [try the synthetic issue attachment](testdata/trace-branch.synthetic.json) using **Open branch**. Branches keep relative timing and relationships, which may still identify a workflow.

[Try the OpenAI Agents SDK example](examples/openai-agents/README.md) to inspect an explicit handoff and a failed function offline. Open its synthetic JSON directly in **Trace explorer** or use the optional Python processor in a dedicated application.

## What can I debug?

**Follow one task across agents.** Start with the failing command, see why a reviewer was called and check what came back. [Explore a worked example with the agent tree](docs/debugging.md#understand-a-delegated-task). Each link should lead to recorded evidence. Where the trace runs out, AgentView shows the gap.

| Your question | Start here | Evidence you can inspect |
|---|---|---|
| “Did the answer include the expected finding?” | Trace explorer → select a model call → Check answer | Local exact or substring comparison against a complete text answer |
| “Which tools overlapped across providers?” | Trace explorer → Open OTLP file | Recorded parent links, tool intervals, overlap and missing evidence |
| “Did that test or tool call fail?” | History → Failures → Search session | Supported failure flags/exit codes, input payload, result and following reply |
| “Which files did this agent try to change?” | Files & Diffs → expand a path | Requested patches, repeated edits, tool outcomes and original records |
| “Did the worker recover before the parent reported completion?” | Agent tree → Failure tree | Exact retries by worker, the return path, possible claim conflicts and missing evidence |
| “Why was this child spawned?” | Agent tree → child → Recorded spawn request & result | Delegation instructions, launch receipt and the child's own reply |
| “What tools did the child use?” | Agent tree → child → View tools | Calls, recorded results, reported failures and unknown outcomes |
| “What did the parent do after this child's answer?” | Child answer → Find parent follow-up | Matching Codex agent-message return and following parent actions, with provenance |
| “Which session is receiving updates?” | New activity (2 min) → Live activity | Newly observed messages and tool events, including child-source activity |
| “Why is the agent repeating work?” | Tools or Context changes → Search session | Repeated requests/results and supported compaction markers to investigate |
| “How do I report a confusing trace?” | Record provenance → Export redacted evidence | Source positions and structural evidence with payloads and paths omitted |

AgentView exposes recorded evidence. It cannot establish process liveness, whether a child reply was actually used, or overall task correctness. Missing records and unsupported formats remain gaps. See the [debugging walkthroughs](docs/debugging.md) for practical steps and how to interpret each result.

## Find conversations that need attention

Choose **Needs attention** above the conversation list. The count includes each conversation once, even when several child agents recorded failures. Your provider, search and activity filters apply. **All history** includes older conversations. In **All sources**, only matching files contribute.

Each source shows its last failure in record order. A tool, hook or API failure can predate recent activity or a successful retry. Missing timestamps stay unknown. Choose **View failures** beside an agent to search its transcript across pages, excluding inherited context and checkpoint replays. Rovo filters the current saved window. Unreadable sources and partial coverage can hide evidence.

Use **Mark reviewed** to hide a source from **To review**. Choose **Reviewed → Undo review** to restore a tab-local mark. In a dashboard opened from the Mac companion, use **Reopen** for a finding labeled **Mac inbox**. A new failure or source replacement brings the source back. Each conversation can have both reviewed and unreviewed agents. Mac inbox reviews sync with the native app and survive restarts. Other reviews clear on reload, including all marks in standalone `agentview serve`. They leave the transcript untouched and say nothing about whether a failure was fixed.

This works in metadata-only mode. Start the dashboard with `--include-content` to inspect recorded payloads and results.

## Review edits from one session

Run `agentview serve --include-content` on a trusted machine and select a Codex or Claude Code source. Open **Files & Diffs**, filter by filename and expand a path. Each attempt shows its own tool result. Open **Request** to inspect the original input, linked result and transcript positions. **Refresh** reads new activity without changing your History filters.

This is a transcript view, not a Git diff. It groups exact path labels from Codex `apply_patch` and Claude `Edit` and `Write` requests. A failed or unconfirmed request is not evidence of a successful edit. Writes show requested contents, not inferred insertions. Shell edits and other agents' work are not included. No workspace files are opened. Metadata-only mode does not load this evidence.

The view reads up to 25 history pages or 16 MiB of event text, then processes up to 500 file operations or 2 MiB of edit inputs. Check warnings for omitted records and partial reads.

## Check local Git worktrees

Run `agentview status` from anywhere inside a checkout to see staged, unstaged,
untracked and conflicting entries across its registered worktrees. The compact
view shows the current checkout and up to four siblings with changes, extra
commits or an observation gap requiring attention. Use Git 2.50 or newer on
macOS or Linux with local repositories you trust.

```sh
agentview status
agentview status --repo ./service --base refs/heads/main
agentview status --all --paths
agentview status --json
```

Ahead and behind count commits relative to a local base. The default tries
the local `origin/HEAD` target, `origin/main`, then `main`. Use a full
`refs/heads/…` or `refs/remotes/…` ref to choose another local base. The command
reads Git metadata and never fetches, modifies the worktrees or opens agent
sessions. Git ignore rules apply. Untracked directories may count as one entry,
and nested submodule edits are omitted.

Text is the default in terminals and pipes. `--json` returns one versioned
report with every checkout. Absolute checkout paths require `--paths`.
Branch labels and commit IDs are included when available. Partial coverage
identifies unavailable observations, such as a missing checkout or configured
clean filter. Exit code 0 means a report was emitted, even with gaps or
conflicts. Exit code 1 indicates a scan or output failure, and 2 indicates
invalid input.

### Did the checkout change after tests passed?

Run `agentview status --fingerprint` before a check and again before relying
on its result. Compare the **current checkout** keys (`input_fingerprint`
with `--json`). If they differ, rerun the check, even if the commit and
number of dirty files are unchanged. Keep these keys private.

Only this option reads file contents for fingerprinting. It compares two
observations of the physical checkout, branch, HEAD, index, tracked files
and non-ignored untracked files, including paths, permissions and bytes.
It excludes ignored untracked files, other worktrees, environment variables
and external dependencies. Matching keys cannot prove that tests ran or
detect every transient change between reads. AgentView stores no keys.

The command exits 1 without a report if it cannot get a stable key. This
includes missing HEAD, conflicts, configured clean/process filters, symlinks,
submodules, unsupported paths or index flags, and exceeded limits. Allow
up to 10,000 files, 32 MiB per file, 256 MiB per pass and 1 MiB per Git
file listing. Ordinary `status` does not require a fingerprint.

## Return to a recorded session

Select a Claude Code or Codex session in the dashboard and choose **Copy resume command** beside the session ID. Paste the command in a terminal in the original project directory. AgentView copies only `claude --resume UUID` or `codex resume UUID`; it never starts the agent. If clipboard access is unavailable, copy the displayed command manually.

The control requires a unique, available main session with a full UUID in the current inventory. It is hidden for workers and ambiguous or unsupported IDs. An exported transcript may not exist in your CLI's local session store. With `--include-content`, the heading also shows the title and recorded branch when the observer provides them. That branch is historical, not a check of your current checkout.

## Hand off a checkout to another agent

Run `agentview resume` from inside a checkout to get a copyable brief with its
current Git changes, other worktrees that have changes, and any observation
gaps. Text is the default. Use `--json` for a versioned brief and
`agentview status --paths` to locate the checkouts.

```sh
agentview resume
agentview resume --repo ./service --json
agentview resume --agent codex --session SESSION_ID --include-content
```

The default brief uses Git only. To associate a local Claude or Codex session,
provide both its provider and exact session ID. Run `agentview verify` from the
checkout root to list session IDs. Add `--include-content` to summarize recorded
Go test, build and vet outcomes recorded at that checkout root. The brief omits private paths, raw branch names, session IDs and
transcript content. A missing, ambiguous or out-of-scope session leaves a Git
brief with a gap.

Recorded checks describe the selected session. A matching revision alone
cannot establish that the files match what the session tested. Run
`agentview resume` again to refresh the brief before acting on it.

## Verify work across agents

From the directory where you started Claude Code or Codex, list local sessions. Then inspect the matching parent, the children it launched and their recorded checks.

```sh
agentview verify
agentview verify --include-content
# When several sessions match, select the exact ID from the list
agentview verify --agent codex --session SESSION_ID --include-content --json
```

Look for an earlier pass followed by an edit, a child with a launch receipt but no recorded answer, or tests run against a different commit. The summary omits prompts, paths and command arguments. The command reads local records and never launches agents or runs tests. Check recognition in this CLI starts with Go test, build and vet. [See examples, evidence requirements and limits](docs/verification.md).

If the 32 MiB file limit stops verification, retry the same session with [`--large-summary`](docs/verification.md#long-sessions) and `--include-content`. It reads from the beginning so earlier failures and later edits stay in order.

### Ask your coding agent before a PR

With a recent AgentView on your agent's PATH, install just the skill you want.

```sh
agentview skills install --agent codex
agentview skills install --agent claude
```

In the main conversation, use `$agentview-verify` in Codex or `/agentview-verify` in Claude Code. Try asking “Which tests ran after the last edit, and did every worker report back?” The agent receives a redacted summary of local transcript evidence. You decide which checks to run. [Setup, examples, privacy and removal](docs/verification-skill.md).

### Try the command without a provider account

Did a successful test predate the final edit? Try the [verification command](docs/verification.md) on two synthetic Codex sessions from the repository root.

```sh
agentview verify --agent codex --file testdata/verify/a1_pass_then_patch.jsonl --include-content
agentview verify --agent codex --file testdata/verify/a3_narrow_rerun.jsonl --include-content --json
```

The first report shows a pass followed by an edit. The second separates the narrow rerun from the earlier suite. The command reads local Claude Code or Codex records and recognizes Go checks. It never executes a command from a transcript. Reports can include paths and command arguments. Keep them private.

## Check what an agent verified

Select a Codex or Claude Code transcript and open **Verification**. This works even when the agent reported zero failures. From **Needs attention**, choose **Verification** beside a specific source to inspect a child directly. Launch with `--include-content` because commands, outputs and messages are needed. Verification analyzes the chosen source on demand and runs no commands.

| Question | Evidence to inspect |
|---|---|
| Did a failed check recover? | Open **Retry** and compare the failed result with the matching rerun. A narrower test or a different directory argument stays separate. Other tool retries match exact tool and input text and report tool outcomes only. |
| Was there an edit after a passing check? | Open **Edit** to compare the check, successful edit tool return and any later matching run. A recorded edit cannot establish which workspace revision was tested. |
| What supports the final reply? | Open **Completion claim** to compare a standalone reply such as “Done.” or “All tests passed.” with checks after the latest user message. Earlier tasks cannot support it. A missing check means verification was not observed in the supported formats. |

A successful tool return needs supporting test output. Cached results, empty runs and missing evidence stay distinct. The table shows examples of supported literal requests.

| Runner | Example | Passing evidence |
|---|---|---|
| Go | `go test -run TestCart ./...` | An uncached `ok` package line |
| pytest | `pytest -q tests/test_cart.py` or `python3 -m pytest -k cart` | A final pytest summary with at least one pass |
| npm | `npm test` or `npm run test:e2e` | Consistent passing Node TAP or spec, Jest, Vitest or Playwright list reporter counts. A script exit alone is inconclusive. |
| Maven | `mvn test` or `./mvnw verify -Dtest=CartTest` | Aggregate test counts with at least one executed test and no failures or errors |
| Gradle | `gradle test` or `./gradlew :shop:test --tests CartTest` | Passing events or test counts under the requested task. A successful build alone stays inconclusive. Enable test logging to capture individual results. |

Commands and directory arguments must match exactly for retries. Compound shell commands, unsupported flags, clipped output and ambiguous pairings can leave gaps. A recorded result cannot establish overall task correctness.

Findings use source order within one frozen history read. Expand an event for its payload and **Record provenance**. **Reload evidence** includes later activity. Reads stop at 25 pages or a 16 MiB event budget. Incomplete history limits conclusions. The review queue stays independent of these findings.

### Review tests delegated to a child

1. Open **Verification** on the parent. Under **Delegated checks**, select the child whose work you want to inspect. AgentView reads only the child you choose. The list covers that child’s recorded history. Its original assignment provides context and does not establish which task caused each check.
2. Expand **Parent request and launch result** to see the assignment, receipt and any linked later parent edit. A launch receipt alone cannot tell you when the child finished.
3. Select a test attempt to inspect its command, directory argument, result, nearby child edits and source records. Compare it with the parent’s recorded scope. Choose **This agent** to return to your original finding.

For example, a child may pass `pytest -k cart` while the parent’s broader `pytest` run fails. Both results remain visible in their own histories. Even identical commands and paths cannot prove that agents tested the same working copy or revision. Child checks never change the parent’s completion assessment.

Linking requires a uniquely paired direct launch, a readable child and consistent session identities. Missing returns, resumed tasks, ambiguous IDs or incomplete histories can prevent linking. Open the individual child from the agent tree to inspect it separately. **Reload evidence** refreshes the parent and rebuilds the list. Each selected source has its own read boundary.

### Did the test run before or after the change?

In **Verification**, choose **Workspace revisions**. To include a child, select it under **Delegated checks** first. **Compare with** lists the parent’s recorded changes first, newest first, then the child’s. Select an edit or a Git observation. Expand a test attempt to inspect the command, scope, native result, and source records. **Replay coordination** opens the delegation timeline for a linked child.

If a child passes `go test ./...` and the parent then edits a file, look for **Before edit**. A narrower `go test -run Cart ./cart` stays separate. A fresh matching rerun in the same agent and recorded directory can account for an earlier pass. Its prior attempts stay visible. Timing across agents requires a launch or return that establishes the order. A Codex spawn receipt or an asynchronous Claude launch alone cannot establish that the child finished. Without a proven order, expect **Order unknown**.

For a Git comparison, the transcript must already contain three consecutive, separately completed tool calls in one directory. For example, ask the agent to run each line as a separate request.

```sh
git --no-optional-locks status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none
go test ./...
git --no-optional-locks status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none
```

**Matching Git observations** means that the same agent recorded the selected clean commit on both sides of that check. Dirty reports, different commits, changes during the check, and missing or overlapping evidence stay separate. With only an edit, the comparison establishes recorded order. With neither, individual attempts remain available. Incomplete histories can prevent comparison.

AgentView never inspects the live working copy or runs these commands. Recorded directories are hints. Even two clean reports cannot establish identical files across agents or exclude ignored files, concurrent edits, or changes between observations. These results describe recorded tests only.

## Open the dashboard

To build from source on macOS or Linux, install Git, Make and Go 1.25+. The module selects Go 1.26.10 automatically.

```sh
git clone https://github.com/shbhmrzd/agentview.git
cd agentview
make build
./bin/agentview serve --include-content
```

Open the complete local URL printed in the terminal. It contains a per-launch access token. The dashboard discovers `${CODEX_HOME:-$HOME/.codex}/sessions`, `${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects`, `~/.rovo/sessions` and `~/.rovodev/sessions`. New sessions appear automatically. Use `--include-rovo=false` to skip both Rovo folders.

`--include-content` lets you read messages and tool payloads locally; it is not redaction. Omit it for metadata only. AgentView does not upload your transcripts or run commands found in them.

Choose **New activity (2 min)** to find sessions with newly observed messages, tools, or turn events. A skippable first-visit tour explains the navigation; **Take a tour** reopens it later.

**Conversations** shows one row per main conversation and its related child sources, with request excerpts as titles when content is enabled. Child activity updates that conversation; separate chats in the same project stay separate. Use **List view → All sources** for individual files.

**Agent tree** follows a delegation from the parent's request to the child's work. Expand a child to compare the launch receipt with its recorded reply, then choose **View tools** to investigate a failure. **Payload guide** opens an interactive sample call and result. Use **Theme** in the top bar to switch between light and dark.

- Select a session, then an agent in its recorded family.
- **History** pages through the file’s initial boundary; **Live activity** follows newly observed records.
- **Metrics** shows available model, usage, tool counts, failure evidence, unknown outcomes, reported cost estimates, and paired timestamp gaps.
- Filter messages, tools, failures, communication, context changes, or turns; expand payloads and record provenance when needed.
- Search projects/session IDs, switch providers, or choose **All history** for older sources.

Use `--agent codex` or `--agent claude` to select one provider. For a custom root:

```sh
./bin/agentview serve --agent codex --dir /absolute/path/to/sessions --include-content
```

Without `--include-content`, the dashboard shows metadata only. Ctrl-C stops the local observer and leaves agents alone. File activity is not proof of a running process. Accuracy and billing cost stay unavailable without appropriate evidence. See the [dashboard guide](docs/dashboard.md) for metric semantics, privacy, limits, and coverage.

## Observe Rovo sessions (experimental)

```sh
# Browse Claude Code, Codex and both Rovo stores with metadata only
./bin/agentview serve

# Show saved messages and tool payloads from both Rovo stores only
./bin/agentview serve --agent rovo --include-content

# Read one Rovo directory instead of the defaults
./bin/agentview serve --agent rovo --dir /absolute/path/to/sessions --include-content
```

The dashboard and Mac companion watch both `~/.rovo/sessions/` and `~/.rovodev/sessions/` under one **Rovo** entry. Either folder can appear after startup. If the same session ID exists in both stores, choose the source folder or use **All sources**. To find an older session, choose **All history** and search by ID.

AgentView looks for `session_context.json` files under the selected folders. **Latest snapshot** shows the most recent accepted saved window; **Snapshot changed** means the saved document changed, including pruning or replayed history. It does not establish new execution or process liveness. Invalid/incomplete saves keep the last accepted view and show a source warning.

Use **History → Earlier page / Later page** for older records. Changed snapshots invalidate old page cursors; **Refresh** starts a fresh read. Expand a tool result and **Matched input payload** to inspect the paired request, returned content and native outcome. Pairing and filters cover the displayed window only. Agent trees, whole-session search, and the conversation outline are unavailable for Rovo until supported evidence exists; fork metadata never implies spawned children.

The dashboard selects the latest 120 non-private parts, with omitted counts and revision/part provenance. Each read validates the entire snapshot (default 1 MiB, configurable up to 16 MiB with `--max-record-bytes`); displayed payloads are capped at 8 KiB. Titles from adjacent `metadata.json` require `--include-content` and are observed separately. See the [Rovo dashboard contract](docs/dashboard.md#rovo-saved-snapshots) for metadata, export and cache limits.

## Find repeated work

Select a session and open [Repeated work](docs/repeated-work.md) to inspect recurring tool requests, their results and nearby compaction records. Exact argument comparisons require content. A repeat following a failure is a possible retry.

## Walk through a failed test

1. Select a conversation and the agent that ran the command, then open **History**.
2. Select **Failures** and click **Search session** to search beyond the displayed page. Searches cover the selected source; inspect a child's source separately when needed.
3. Expand the result and **Matched input payload**. Compare the actual arguments, output and recorded outcome. **Open full request** retrieves input beyond the carried excerpt; **Find result** returns to the result.
4. Use **Find following reply** to read what the assistant said next. Chronological proximity does not prove it used or understood the result.
5. Open **Record provenance** when you need the native record type, call ID or byte range. **Clear session search** returns to chronological history.

### Try it without an agent account

After building, run this instead of the normal `serve` command:

```sh
./bin/agentview serve --demo
```

Open the printed URL and select **Investigate the failing discount test…**. The binary includes both [synthetic sessions](testdata/debugging-demo/README.md). The demo never opens your session directories, runs recorded commands or calls a model. Follow the [demo walkthrough](docs/debugging.md#try-the-demo) to inspect the failure and child task. Stop the demo with Ctrl-C.

## Search recorded failures across sessions

Only the explicit `index` and `search` commands use SQLite. Try them with a dedicated private directory and the bundled synthetic transcripts. Each index run prints one JSON report per selected file.

```sh
store="$(mktemp -d)"
./bin/agentview index --store "$store" --agent claude --file testdata/claude.synthetic.jsonl
./bin/agentview index --store "$store" --agent codex --file testdata/codex.synthetic.jsonl
./bin/agentview search --store "$store" --failures --context 2 --verify
```

Each match has a file path, generation, byte offset and block number. The Claude failure points back to its recorded tool request. With positive [`--context`](docs/index-context.md), a recorded request or result can include its unique counterpart even when it falls outside the neighboring events. Use `--tool bash`, `--session <session_key>`, `--project <directory>`, `--kind tool.result`, or RFC3339 `--since` and `--until` filters. The lower time bound is inclusive and the upper bound is exclusive. Time filters exclude records without a source timestamp. Results are metadata only. A missing failure flag does not establish success.

For your own transcripts, `--default-store` reuses `~/.agentview-index` across shells. It is the same directory as `--store "$HOME/.agentview-index"`. Use `--store DIR` instead to keep projects separate or if your home is on a shared filesystem. Neither command chooses a store implicitly.

```sh
./bin/agentview index --default-store --agent codex --dir "${CODEX_HOME:-$HOME/.codex}/sessions"
./bin/agentview index --default-store --agent claude --dir "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects"
./bin/agentview search --default-store --failures --limit 10
```

Only `index` with an explicit source creates a missing store. Rerun it to pick up retained changes. Each run scans once and replays saved prefixes to restore request pairing. Recovery time grows with the number of bytes already indexed. There is no background scan.

Claude and Codex support directory discovery. Copilot accepts explicit JSONL files. Rovo replacement documents remain available through the existing observer. The browser dashboard, `inspect` and `follow` continue to work independently of this index.

### Where else did this command fail?

To compare the exact shell command in recent indexed failures, explicitly allow a local reread of the original transcripts:

```sh
./bin/agentview search --store "$store" --failures --include-content \
  --command 'go test ./...' --context 2 --limit 100
```

AgentView checks the indexed prefix of each candidate source and compares the command text of paired Claude `Bash` and Codex `exec_command` requests. Quotes and whitespace in the recorded command matter. It does not run the command, compare environments or infer a common cause. Use `--project` to narrow the search. The index and results stay metadata-only. Avoid secrets in `--command`: your shell history and process list can expose arguments.

`--limit` bounds the failure candidates **before** comparison. `at_limit` means older evidence may be outside the window. Check `command_coverage` for counts of candidates compared, changed, unavailable or unsupported (including unpaired results and request arguments clipped beyond 1,024 bytes). No match does not rule out a failure in skipped records. Archived generations cannot be searched by command.

### Check coverage and retention

- Search covers previously indexed sources. A partial final line waits for a newline. A scan error returns a nonzero exit code. Files that never reached a checkpoint can be absent from coverage. Review index output for errors and pending tails.
- Coverage counts current sources for the selected provider, including size changes and unavailability. Size alone cannot detect rewrites. With `--verify`, AgentView rereads the stored prefix of matched current files. A matching prefix may still have newer unindexed data. Existing rows remain searchable after a file disappears.
- A changed prefix starts a new generation. Use `--archived` to include earlier generations. Identical prefixes across file replacement can look like appends. Copied files are separate observations. Session counts and inherited records cannot establish unique executions.
- Paths, hashes, structured tool categories, source times, failure evidence and event links are sensitive. The store excludes prompts, commands and tool payloads. Unknown tools map to `other`. Query output contains local paths. Keep the directory private and avoid sharing it.
- To clear all generations in the selected index, run `./bin/agentview index --default-store --clear` or `./bin/agentview index --store "$store" --clear`. This removes the searchable rows. Physical erasure of storage pages and backups is outside its scope. To rebuild, index the desired sources again. Clearing loses retained metadata for missing originals. For a reversible rebuild, use a new directory and check the coverage first.

## Run the experiment

Use Go on macOS or Linux. The module requires Go 1.25+ and selects Go 1.26.10 with Go’s automatic toolchain management. The older Go 1.22 linker can produce binaries rejected by recent macOS versions. The internal index uses a Go SQLite driver that builds without cgo. The dashboard embeds its HTML, CSS and JavaScript. No separate database server or frontend build is required. Node.js 20+ is required only for browser view-model tests.

```sh
go build -o bin/agentview ./cmd/agentview
./bin/agentview inspect --agent claude --file testdata/claude.synthetic.jsonl
./bin/agentview inspect --agent codex --file testdata/codex.synthetic.jsonl
./bin/agentview inspect --agent copilot --file testdata/copilot.synthetic.jsonl
./bin/agentview inspect --agent grok --file testdata/grok.synthetic.jsonl --format jsonl
./bin/agentview inspect --agent rovo --file testdata/rovo.synthetic.json
./bin/agentview adapters
```

All demo inputs are [original synthetic fixtures](testdata/README.md). No agent is started and no model is called. Terminals show compact text; pipes and redirected files receive JSONL. Choose explicitly with `--format text` or `--format jsonl`. Prompts, responses, and tool payloads are omitted by default.

| Adapter | Selected input | Validation level |
|---|---|---|
| `claude` | Native transcript JSONL | Fixture/process tests and native seed/resume checks |
| `codex` | Native rollout JSONL | Fixture/process tests and native seed/resume checks |
| `copilot` | Copilot CLI `events.jsonl` | Source-backed fixtures/process tests; native access blocked by account policy |
| `grok` | [Grok Build `updates.jsonl`](docs/grok.md) | Pinned schema and synthetic CLI tests, explicit files only |
| `rovo` | Rovo CLI `session_context.json` | Native seed/resume and paired tool checks with `rovo legacy` 202612.18.1; fixtures/process tests |

Copilot, Grok Build and Rovo are experimental adapters. This does not advertise Copilot IDE/cloud or Rovo cloud agent support. See [provider format evidence](docs/provider-format-evidence.md).

To inspect a real source, explicitly supply its path:

```sh
./bin/agentview inspect --agent claude --file /absolute/path/to/transcript.jsonl
./bin/agentview follow --agent codex --file /absolute/path/to/rollout.jsonl
```

Add `--include-content` only when you want user-facing transcript text and tool arguments/results in the output. Recognized reasoning/thinking records remain omitted. Opting in is **not redaction**; output may contain sensitive data. Redirected output is your own copy and is not managed by AgentView. No history is persisted by AgentView yet.

## Follow a session directory

```sh
./bin/agentview follow --agent codex \
  --dir "${CODEX_HOME:-$HOME/.codex}/sessions" \
  --history none --include-content --format text --poll 500ms

./bin/agentview follow --agent claude \
  --dir "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects" \
  --history none --include-content --format text --poll 500ms
```

Leave the observer running and continue an existing session or start another in the selected directory. New nested directories and files are discovered automatically. `--history none` is the directory-follow default: existing messages are read to initialize decoder context but are not displayed. Records completed after each file's startup boundary are displayed. Newly discovered files are read from the beginning, including records written before their first discovery. This is discovery of persisted sources, not proof that a native process is running.

Use `--history all` to include existing messages and continue following. Use `inspect --agent codex --dir PATH` to reprocess a fixed discovered set once and exit. `--file` and `--dir` are mutually exclusive; directory mode supports Claude, Codex, and opt-in Rovo (snapshot behavior below).

Text output summarizes initialization, hides intentionally ignored reasoning/duplicate records, and reports each unsupported native type once. Long content is truncated for terminal readability. Use `--format jsonl` for the full event stream and every diagnostic. Startup `source.ready` events mean the reader caught up, not that an agent is active. `record.oversized` means a record exceeded the configured byte limit; the source file is untouched.

**Directory observation is an ephemeral developer preview.** Restarting establishes fresh startup boundaries: there is no saved cursor or automatic catch-up for downtime. Use history mode or inspection when those records matter. Discovery limits, filtering, event phases, and recovery behavior are documented in the [directory guide](docs/directory-observation.md).

## Command behavior

`inspect` reads through the byte size at the first successful open. It reports an incomplete final line without parsing it and exits. It does not chase appends past that boundary. A detected source replacement or rewrite during inspection fails the command; use a stable copy if needed. This is a bounded inspection, not an atomic filesystem snapshot.

With `--file`, `follow` reads existing history and then checks for appends every second. Use `--poll 500ms` to change the interval (minimum 100 ms). Ctrl-C stops AgentView only. On termination, the CLI attempts graceful cancellation and uses a 500 ms fallback to exit its own process if output is blocked. Pending output can be dropped and the final JSONL line can be partial. The live stream has no persistent checkpoint. After the first successful read, missing/inaccessible sources produce a diagnostic and are retried. On detected replacement, truncation, or rewrite, the reader reports a new generation and starts from the beginning; repeated or missing history is possible and explicitly reported.

Rovo uses replacement snapshots rather than appended records. `follow --agent rovo` reads a bounded complete JSON document and emits a `snapshot.updated` boundary followed by its current contents. Replace the prior snapshot projection; do not append those contents as new execution. Every event carries `capture_mode: snapshot_observation` and a source revision; part positions are revision-local indices, not byte offsets or invented native message IDs. Identical bytes are suppressed even after inode replacement. Invalid JSON or unsupported known shapes retain the last accepted revision. A revision change may represent pruning or an empty history, not new activity.

**Single-file CLI inspection/follow defaults to the first 254 parts, including ignored system/thinking parts**, followed by an omission diagnostic if more exist. To reach the newest messages, opt into a bounded window:

```sh
./bin/agentview inspect --agent rovo --file /path/to/session_context.json \
  --snapshot-window recent --snapshot-limit 100 --include-content

# Keep replacing the recent window as the selected session is saved:
./bin/agentview follow --agent rovo --file /path/to/session_context.json \
  --snapshot-window recent --snapshot-limit 100 --include-content

# Read an adjacent page using a cursor printed by a previous inspection:
./bin/agentview inspect --agent rovo --file /path/to/session_context.json \
  --snapshot-cursor '<previous_cursor or next_cursor>' --include-content
```

Use `--snapshot-window first` to start at the beginning. Windows contain up to 254 non-private parts (default 254); system/thinking parts are excluded without consuming the window limit. Unknown parts still consume a slot and produce a diagnostic. JSONL output includes `snapshot_coverage` on the boundary with omitted counts, original part indices, and previous/next cursors; text output prints the same navigation and coverage. Cursors fix the source, scope, byte revision, and page size. A changed/pruned document rejects the old cursor with exit code 1: start a new window. Cursors are inspection-only; use `follow --snapshot-window recent` to follow changing snapshots. Pairing is limited to the selected window, so a result whose request lies on another page has an explicit evidence gap. Snapshot positions and occurrence IDs are observation provenance, never invented native message IDs.

The byte limit still applies to the **entire** snapshot, including omitted parts; both file formats default to 1 MiB (maximum 16 MiB). Increase `--max-record-bytes` explicitly for larger documents. Windowing bounds the projected output, not the acquisition cost: each read still validates the complete bounded snapshot. The reader checks file identity/size/modification time around a snapshot read; this is not a transactional filesystem snapshot or a guarantee to observe every intermediate save. These options apply to explicit Rovo files; dashboard discovery remains separate work.

Input is limited to regular files. Final-component symlinks are rejected; trusted ancestor directory symlinks can resolve normally. Sources are opened read-only and without blocking on a FIFO. Maximum record size defaults to 1 MiB; `--max-record-bytes` accepts 1 byte through 16 MiB. Oversized input is discarded until its newline with a diagnostic. Single-file batches read at most 4 MiB and return at most 1,024 records. Directory batches use the greater of 4 MiB and the configured record limit plus one byte, retaining the same record-count bound. At most 255 message blocks per record are projected, followed by an explicit omission diagnostic if needed.

Exit codes: 0 means the inspection completed or following was cancelled; 1 means an I/O failure; 2 means invalid arguments. A zero exit code does not mean all records were understood: inspect `record.invalid`, `record.unsupported`, `record.oversized`, and other diagnostic events.

## What the output means

- `source` identifies the selected input, reader identity, and reader-local generation. Independent history/live readers have independent counters.
- JSONL sources use byte offsets; snapshots use a revision and optional part index. `adapter_version` identifies the decoding contract.
- `session_key` namespaces native session IDs by provider and `--scope` (default `local`). Use distinct stable scopes when combining different hosts/accounts. Source paths identify selected inputs, not canonical session identity. Scoped occurrence IDs remain attachment-local and can differ from pre-adapter prototype IDs.
- `occurrence_id` identifies an occurrence in this attachment. It is not a durable cursor or cross-export deduplication promise.
- `occurred_at` is the source timestamp when valid; `time_status` distinguishes a valid source time, an absent timestamp, and an invalid timestamp. `observed_at` is when AgentView projected the record. Late import does not make historical activity current.
- `execution_state` stays `unknown`. File changes, a recorded turn ending, or an assistant saying “done” cannot establish task success or current process state.
- `tool.requested` records an invocation request; it does not prove execution began. `tool.result` exposes native error flags or supported process-exit evidence; absent evidence remains unknown.
- Claude parent IDs identify conversation records, not parent agents. Codex thread IDs and optional group session IDs are separate fields.
- Copilot preserves `checkpoint_replay` and `native_agent_id` when supplied. These are source facts; a subagent tree and current execution state are not inferred from them.
- Content-free diagnostics describe malformed, unsupported, skipped, and changing input without printing raw record contents.

Each source follows physical record order; directory output interleaves sources without claiming a global causal order. Reconstructing compacted/branched conversations, current approval state, complete native subagent lineage, browser access to the CLI index, and configurable retention are future work. Redacted structural investigation exports are available from the dashboard. The browser provides source-level search, partial recorded relationships, paired tool timing, and available usage counters. Native smoke tests have exercised newly created Claude Code 2.1.316 and Codex CLI 0.149.0 JSONL sessions. Those checks covered a seed response and a second response after resuming the same disposable session while AgentView followed its file; they do not establish compatibility with other versions or storage formats. Some Codex histories use other storage formats and are not covered by this JSONL reader.

The reader checks file identity plus bounded prefix and pre-cursor content anchors. It detects common same-inode truncate/regrow cases, but cannot detect every edit outside those windows or changes that occur and are reverted between reads. It cannot recover source records deleted before observation. There is no complete-history or exactly-once claim.

## Development and review

See [CONTRIBUTING.md](CONTRIBUTING.md) for contribution scope and safe bug reports.

```sh
make ci           # format, vet, race tests, process integration, fuzz, build
make test         # unit + CLI regression tests
make integration  # actual binary with independent synthetic writer processes
make fuzz         # bounded parser fuzzing
npm ci
npx playwright install chromium
make browser      # real Chromium against disposable session files
make release VERSION=dev  # local archives and checksums in dist/
```

Routine tests use isolated fixtures, make no model calls, and do not touch live agent stores. Go's standard `testing` framework supplies shared adapter conformance tests, 17 subprocess integration scenarios, race detection, coverage, and fuzzing. Node’s built-in test runner checks browser view-model behavior. Reports go to ignored `test-results/`; GitHub Actions runs `make ci` plus Playwright browser tests on macOS and Linux. Tagged releases produce four architecture-specific archives, checksums, and a draft release after verification. In a restricted workspace, use a writable cache, for example `GOCACHE=/private/tmp/agentview-go-cache make ci`.

Release archives produced by the packaging workflow have SHA-256 checksums, but are unsigned and do not include artifact attestations. The preview quickstart above builds from source.

Native compatibility is a separate opt-in check:

```sh
make native-claude
make native-codex
make native-rovo
# If the installed Codex default model is unavailable for your login:
go run ./tools/native-smoke --agent codex --agentview bin/agentview --model <available-model>
```

These commands start up to two model-backed turns in a new disposable session using the installed CLI's login. The test harness owns those child processes; AgentView still only reads an explicitly selected file. Claude/Codex checks require a resumed response at a later source offset. Rovo uses a separate private session store and requires a changed snapshot revision with paired tool evidence; its test allows a literal `printf` command and may need `BILLING_CLOUD_ID` for headless use. The harness prefers `rovo legacy` for plaintext mode; `--rovo-cli acli` selects the older ACLI launcher. The tested standalone CLI labels `legacy` temporary and internal-only, so availability varies by distribution. All checks verify metadata-only output and source integrity, and never use `--last` or copy credentials. Claude has a $0.50 estimated budget per invocation; all providers have a 90-second default deadline per turn. Logs can contain native metadata, so artifacts are private and must not be published unreviewed. No shared history is deleted. See the [testing guide](docs/testing.md).

See the [adapter extension guide](docs/adapters.md), [architecture](docs/architecture.md), and [testing guide](docs/testing.md).

AgentView is licensed under the [MIT License](LICENSE). Copyright 2026 Shubham Raizada. Third-party product names identify integrations and do not imply vendor affiliation or endorsement.
