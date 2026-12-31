# Compare two sessions

Select a session and choose **Investigation → Pin selected session**. Close the panel, choose another session, and pin it too. Choose **Compare pins**. With more than two pins, use the left and right selectors to set the order. Reopen the panel or choose **Refresh comparison** for a fresh read. Closing the panel clears comparison results and keeps the pins.

Pick two sources that cover similar work. For example, compare a test failure that required several edits with a second run of the same task.

1. Check the recorded model and reasoning effort for each source. A missing field means the adapter has no value to report.
2. Compare tool names in recorded order. Open the first differing requests and inspect their arguments and results. The same name can hide different commands. An extra early call can shift the rest of the sequence.
3. Check the supporting tool, hook and API failure records. Locate nearby compaction markers. A failed test can be useful diagnostic evidence, and a context change alone cannot explain later behavior.

## Check a reported Go test

Start the dashboard with `--include-content` for sources you trust. Pin two sessions, compare them and expand **Go checks** in either column. The [cross-provider demo](unified-investigations.md) includes a failed Codex check for `TestRetryDelay`.

1. Read the requested command, package scope, optional name filter and requested directory. Each attempt counts the same command and directory argument within that source. An omitted directory stays unknown. When both requests omit it, different recorded directory hints (including a hint on just one request) keep attempts separate. A result can contradict a request's context but cannot supply a missing request hint.
2. Check the paired tool outcome and **Record provenance**. Codex can report a process exit code. Claude Code can report a tool error flag. Neither establishes that tests ran. Package summaries are output lines only. A package can have no test files, return a cached result or find no matching tests even when the process exits successfully.
3. Open **Later edit request** to inspect the next supported edit after the result. **Same command after edit tool returned** links a later identical request when its return is also available. Use **Previous** and **Next** to compare earlier attempts. A narrower filter or different requested directory starts a separate count.

For example, if `go test ./...` fails in `/checkout/a` and passes in `/checkout/b`, **Verification** keeps the failure and pass separate. The second check cannot clear the first failure or refresh a pass in the first checkout. If both requests lack all directory evidence, their literal inputs can still match. This does not prove they ran in the same workspace.

Recognition is deliberately narrow. It accepts direct Claude Code `Bash` calls with only a `command` argument and Codex `exec_command` calls with `cmd` and optional absolute `workdir`. Commands use `go test`, an optional `-run TestName` and at most one relative package pattern such as `.`, `./pkg` or `./...`. Other flags, wrappers, scripts and shell operators are excluded. Package summaries require complete Claude text or a supported Codex JSON result.

**Limits.** Claude Code `Edit` and `Write` and Codex `apply_patch` mark requests in file order. An edit request can fail or change nothing. Missing returns, overlapping calls and incomplete histories can prevent ordering. Other tools and external edits may be invisible. AgentView cannot establish cross-agent order, working-copy identity or which revision was tested from clocks, paths or commits. Two worktrees can share a commit and differ locally.

## Read the coverage before comparing usage

The sequences, failures and compaction markers describe **loaded history**. Each side reads up to 25 unfiltered history pages with a 16 million character budget, or one saved snapshot window. The comparison model accepts up to 10,000 events per side. A page boundary can hide earlier or later steps. Saved snapshots may repeat previous work. An unavailable history means the event counts are unknown.

Model, effort and token counters come from **indexed source metrics**. Their observation boundary may differ from the selected history page. A token difference is the right counter minus the left counter. It describes recorded usage and cannot establish task quality or cost savings.

- Codex input already includes cached reads. Compare cumulative thread counters with the same kind of thread counter, or token-count snapshots with other token-count snapshots.
- Claude Code reports message usage. Input excludes cache reads and writes. AgentView uses the indexed totals with repeated message IDs replaced. Compare these only with Claude Code message totals.
- Missing counters remain unavailable. AgentView withholds differences for incompatible bases, incomplete indexes, shared source identities, forked or inherited work and saved snapshot windows. Even with the same provider, models can tokenize text differently.

See [dashboard metric definitions](dashboard.md) for additional context.
