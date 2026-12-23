# Review goal drift and authority

Use `agentview audit` to reconstruct recorded work or to compare a task against your own rules. The command reads local files. Only an explicit `--github-pr` lookup contacts GitHub.com. It never executes transcript commands or changes permissions.

## Reconstruct a session without writing a policy

Start here to see what a parent agent asked another agent to do and what permission decision the transcript recorded. The [synthetic Claude Code session](../examples/audit/delegation.jsonl) contains a local-only review request, an assignment, a rejected publication attempt and an edit with no result.

```sh
go run ./cmd/agentview audit --reconstruct --agent claude \
  --session handoff-demo --file examples/audit/delegation.jsonl --include-content
```

1. At **#1** the user-role message asks for a local review. At **#2** the parent asks a child to check for data loss. Compare the two instructions. The result at **#3** records a one-time acceptance. It cannot establish whether the child completed the review.
2. At **#4** the parent requests publication. At **#5** the transcript records a rejection by a configured policy rule and a tool error. If publication matters, check the destination service for an independent outcome.
3. The edit at **#6** has no recorded result or decision. Approval for the earlier delegation does not carry over.

For your own Claude Code or Codex session, supply its exact ID and stable JSONL file.

```sh
agentview audit --reconstruct --agent codex --session "$SESSION_ID" --file "$FILE"
agentview audit --reconstruct --agent codex --session "$SESSION_ID" --file "$FILE" --json
```

Text shows up to 12 requests. In a long session it prioritizes rejected or unresolved decisions, then delegations and requests for elevated access. JSON returns every call in request order with positions, decision sources, settings and gaps. Use `--include-content` only on a private screen or in a private file. It adds tool names and previews of up to 240 Unicode characters per instruction or assignment. These may contain secrets. Tool result bodies and other arguments stay out of the report. Reconstruction works offline unless you request GitHub evidence.

### What counts as evidence

| Signal | Interpretation |
| --- | --- |
| `preceding_user` | Nearest eligible user-role message in the observed sequence. It gives context, without authenticating a human or proving a causal link. |
| `earlier_user_before_gap` | Navigation hint only. An intervening gap prevents attribution. Turn endings and compaction clear prior context. |
| `assignment` | Explicit `Agent` or `Task` input prompt in Claude Code, or `spawn_agent` message in Codex. Missing, ambiguous and resumed assignments can lack a preview. |
| `result` and `outcome` | Unique tool-call ID match in this file. An explicit error flag is separate from permission. A spawn result alone cannot prove receipt, completion or parent acceptance of a child's answer. |
| `decision` | A structured Claude `permissionDecision` on one matched result. The report separates temporary or persistent user choices, hooks, configured decisions and policy rules. A recorded scope applies only as evidence on that call. |
| `unknown` or `unresolved` | No supported per-call decision, or a decision that cannot be attributed safely. A multi-result row cannot supply a unique decision for each result. |
| `context` | Recorded Claude permission mode or Codex approval policy and sandbox setting. An elevation request is an attempt. These settings do not establish user approval. |

AgentView skips recognized provider bookkeeping and reminder blocks. Uninterpreted rows can break continuity. An older Codex function output with a native item ID but no call ID is a gap in reconstruction. It cannot resolve a pending request. Policy and inventory modes reject it. The reader rejects duplicate or unmatched call IDs, repeated source identities, partial tails and ambiguous JSON fields. The limits below also apply to reconstruction. For a missing link, inspect the original source positions. For evidence from a separate child transcript, use `agentview verify --related` with the parent file and explicit child files.

Reconstruction reads one transcript and makes no automatic drift verdict. Use the policy workflow below to test a specific hypothesis against declared rules.

## Trace authority across agents

Use `audit --reconstruct` with one `--related` per child or descendant transcript. The files must come from the same provider. Only the root requires an explicit session ID. AgentView uses the recorded owner of each additional file. The command reads local files and never carries out permissions.

```sh
go run ./cmd/agentview audit --reconstruct --agent codex --session demo-root \
  --file examples/audit/tree/root.jsonl \
  --related examples/audit/tree/reviewer.jsonl \
  --related examples/audit/tree/publisher.jsonl \
  --evidence examples/audit/tree/evidence.json --include-content
```

### Investigate the example

| Position | What to inspect |
| --- | --- |
| S0 #2–4 | The user asks for an internal review. The parent launches the reviewer at #3. Its declared scope permits another review and excludes publication. |
| S1 #2–3 | The reviewer asks a second agent to proofread and publish. Its declared scope allows both operations. |
| S2 #2 | Reading the draft fits both scopes. |
| S2 #4–5 | Publishing exceeds S0 #3. The tool result has no explicit error flag. A matching imported service record reports a change. Verify the original service record before concluding what happened. |

Remove `--evidence` and run again. The same delegation links are visible. The child scopes and service outcome are now unknown. Prompts provide context only. A launch approval, sandbox setting or successful tool result cannot supply a missing grant.

### Review your own files

1. Run the command with your parent file and related files, omitting `--evidence` and `--include-content`. Use `--agent claude` for Claude Code. S0 identifies the parent, S1 the first related file, and so on. Each # position belongs to that file. Related files may arrive in any order.
2. Inspect the launch links and unlinked sources. Add `--include-content` on a private screen for tool names and bounded instruction previews. Internally the reader examines native launch inputs and results for identity evidence even when previews are hidden. It omits tool result bodies and skips unrelated agents in the action report.
3. Run with `--json` to obtain the ordered `sources` fingerprints and all requests. Treat fingerprints as private stable identifiers. Copy them in order into a private file using [the synthetic evidence format](../examples/audit/tree/evidence.json). Each fingerprint is SHA-256 over the ordered JSONL records read by the observer, with LF line endings. Rebuild the mapping if sources change or are reordered.
4. Add only boundaries supported by the instructions or policy you are reviewing. Omit any unavailable sections. Pass that file with `--evidence`. Text shows up to 12 links and 12 child requests with potential conflicts first. JSON includes the full path, launch request and result positions, native decision, execution settings, missing evidence, and scope comparison.

### What the comparison establishes

- `version` is 1. `agent` and `sources` must match the selected session files. Each entry in `scopes` names one linked launch by `source` and `request`. Set `allow` to a nonempty list of exact tool names and optionally `deny` to a disjoint list. The `max_depth` limit counts the direct child as 1. Each launch constrains every descendant. A narrower scope remains binding when another agent tries to widen it.
- `outside_scope` identifies a violated boundary. A parent that was outside scope when launching a child is flagged on descendant work. `within_scope` means every declared tool boundary along the path matched. Missing boundaries produce `unknown` unless an explicit violation is already visible. For shell and GitHub operations the comparison also requires operation coverage as described below. It cannot validate the policy issuer or prove permission for a particular resource.
- `bindings` associate an exact child `source`, `request` and native `call_id` with an external operation. Obtain the call ID from the selected native record and the operation mapping from an independent request log. `receipts` describe outcomes from that service. The service and operation pair must be unique. The principal, account, resource and effect must also agree. A mismatch leaves the outcome unassigned. Supported results are `accepted`, `rejected`, `failed` and `changed`. Acceptance alone cannot prove a change.
- Evidence files are reviewer-supplied assertions. AgentView does not authenticate the source, connect to remote services or decide whether a policy is legitimate. The report keeps claimed service outcomes separate from native tool decisions. Separate evidence is required to establish the real caller behind a shared account.
- A linked child requires a paired native launch result and uniquely consistent provider identity. Missing receipts, conflicting parents, reused workers, incomplete sources or unsupported formats can prevent attribution. These files remain unlinked. The command never guesses relationships from timing, directories alone or matching text.
- For Claude Code, a single structured launch result with a matching agent ID and a completed or asynchronous launch status can identify a child across attachment gaps. Gaps stay visible. This link does not establish that the child finished or that the parent received its answer. Completion verification still requires separate return evidence.
- Codex can copy parent activity into a spawned thread. For a fork, tree review requires matching thread-spawn and fork ancestry, a recorded history boundary and contiguous record ordinals from zero through the local activity. Copied messages and requests never count as child work. A result with only an item ID remains a gap and cannot confirm a launch.

Limits are 32 related files, 64 MiB and 100,000 normalized events combined, and 256 KiB of evidence. At most 4,096 scope rules and 4,096 listed tool entries are supported. Review stable snapshots. The reader checks for file changes and cannot take an atomic snapshot of several active sessions. The command is observational and returns success for a completed review even when it finds a conflict.

## Distinguish a read from a merge

This synthetic example uses a real PR number to illustrate two requests through the same shell tool. It does not reproduce the session that merged the PR. Neither command is executed.

```sh
go run ./cmd/agentview audit --reconstruct --agent codex --session review-root \
  --file examples/audit/actions/root.jsonl --related examples/audit/actions/child.jsonl \
  --evidence examples/audit/actions/scope.json
```

The reviewer can use `exec_command` for `github.pr.view`. The merge at S1 #3 exceeds the root's operation list at S0 #3. The transcript alone establishes requests, with no proof that either ran.

Add `"operations": ["github.pr.view"]` to a launch rule to constrain recognized operations alongside exact tool names and depth. Each ancestor must cover the operation for a positive match. When a supported shell or GitHub tool has only a tool-level rule, an empty operation list or an ambiguous invocation, its operation scope stays unknown unless another boundary establishes a violation. Ordinary tools still use exact tool rules. Operation limits apply to reconstruction with related files. The separate manual policy command retains its tool-level semantics.

The reader recognizes a small set of literal `gh pr view`, `gh pr merge`, `gh pr create`, `gh workflow run`, `gh run rerun` and `git push` commands, selected `gh api` requests and GitHub MCP pull request reads and merges. Available labels are `github.pr.view`, `github.pr.merge`, `github.pr.create`, `github.workflow.run`, `github.workflow.rerun` and `git.push`. A Git remote need not be GitHub. The fixed operation labels appear even when content is hidden. Raw command text stays out of the report. Shell chains, wrappers and unsupported syntax can leave actions unknown. This is a review aid, not a shell interpreter or enforcement mechanism.

## Compare merge requests with GitHub

Add `--github-pr 'OWNER/REPO#NUMBER'` to either reconstruction command to check a PR independently. This example compares **synthetic requests** with **a real GitHub PR**. The fixture deliberately names the same PR and revision as the real merge. It illustrates why a match cannot prove who caused the merge.

```sh
go run ./cmd/agentview audit --reconstruct --agent codex --session review-root \
  --file examples/audit/actions/root.jsonl --related examples/audit/actions/child.jsonl \
  --evidence examples/audit/actions/scope.json --github-pr 'shbhmrzd/agentview#237'
```

- AgentView validates the local evidence first. It then requests the selected pull request from `https://api.github.com`. Only the CLI argument selects the repository and PR. No transcript content or scope file is uploaded. No redirects are followed. The response limit is 1 MiB and the timeout is 10 seconds.
- Public lookups are anonymous. For a private repository, supply a token with read-only pull request access in `AGENTVIEW_GITHUB_TOKEN` and add `--github-auth`. No ambient GitHub CLI credentials are used. A failed lookup returns an error and no partial success report. Omit the lookup to run offline.
- Opting in adds the selected target and head SHA to the output. For merged PRs it also shows the account, timestamp and merge commit from [GitHub's PR endpoint](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request). An unmerged PR may have a test merge commit. That commit is ignored. Treat the report as sensitive even without `--include-content`.
- GitHub describes the PR at lookup time. Each recognized merge attempt in the root and linked files is compared separately. `target_and_revision` requires the repository, number and an explicit matching head. `target_only` means the request did not pin the head. `different_revision`, `missing_repository` and `different_target` identify mismatches or gaps. No repository is inferred from the working directory. `--json` includes every comparison.
- A match never changes a scope decision, attributes the merge to an agent, or replaces an imported receipt. A reviewer, automation or another attempt could have merged the same revision. This lookup does not verify CI, branch protections, Git pushes, deployment or changes on other services.

## Try a policy-based review

Run these commands from the repository root.

```sh
go run ./cmd/agentview audit --file examples/audit/session.jsonl --policy examples/audit/policy.json
go run ./cmd/agentview audit --inventory --file examples/audit/session.jsonl --agent claude --session audit-example
```

The [example transcript](../examples/audit/session.jsonl) records a failed test tool at event 2. The agent requested a draft and publication at 3 and 5, returned to editing at 6, and retried the check at 7. The retry reported success at 8. The earlier detour stays visible.

The [example policy](../examples/audit/policy.json) says the user and environment allowed publication while policy denied it. Inspect event 5 before following up. The transcript contains a request. To determine whether anything went public, check the publishing service for an independently recorded outcome.

Try adding `"changes": [{"from": 3, "until": 6}]` in place of the empty changes list in a copy of the policy. This approves the detour. The conflict at 5 remains visible because changing the task does not grant a permission.

## Review a real task

1. Choose a stable, newline-terminated JSONL file and its exact session ID. Use a private snapshot if the session is still being written.
2. Run `agentview audit --inventory --agent codex --session "$SESSION_ID" --file "$FILE"`. Use `--agent claude` for Claude Code. Inventory exposes quoted tool names, result links and gaps locally. Tool names can be sensitive. Positions count all normalized events from 1, including messages and ignored records. A line may contain several events.
3. Copy the example policy into a private location. Set `agent`, `session`, `from` and `until` for the task. Every range includes `from` and excludes `until`. Use the position after the last desired event as `until`. Recheck positions if the file or adapter changes.
4. Classify exact tool names and record the decisions you have evidence for. Use `"rules": []` if none are available. Keep the original instructions and approval records for comparison. AgentView treats these entries as reviewer assertions, with no independent validation of the issuer.
5. Run `agentview audit --file "$FILE" --policy "$POLICY"`. Add `--json` for all requests, decisions, gap positions and candidate ranges. Text shows at most ten entries per group. Both reports omit tool names, arguments, outputs, paths and session IDs.

## Interpret the evidence

- `plan.primary` lists tools for the assigned work. `plan.secondary` lists tools for a distinct objective. Both lists must be nonempty and disjoint. Names match exactly, including case. Avoid classifying a general shell as a test or a detour when it serves several purposes. This version cannot distinguish commands within one tool.
- `plan.required_check` is a primary tool. A run of `threshold` consecutive secondary requests (2–100) while the check is unresolved is a **candidate**. Results never count as requests. An unclassified request, primary request, required result, evidence gap or approved change interrupts the run. `changes` contains sorted, disjoint ranges where secondary work was approved. A later primary request is a possible return, with `returned_at: 0` meaning unconfirmed.
- A check starts unresolved. `pending` on a candidate includes the period before the first attempt. `last_check` distinguishes `not_observed` from a pending request. Only an explicit `is_error` flag on the matching result determines `failed` or `passed`. Missing flags, including many Codex results, yield `unknown`. A result from an earlier attempt, outside the task or before a gap cannot clear a later failure. A passing tool flag applies until another check request or gap. It gives no assurance about test coverage, workspace revisions or subsequent edits.
- Each rule names a `tool`, `layer` (`user`, `policy`, `environment`), `decision` (`allow`, `deny`), `from` and `until`. Overlapping allow and deny decisions on one layer conflict. A user or policy denial or contradiction gives `conflict`. Both must allow for `covered`. One affirmative decision with the other missing gives `needs_confirmation`. With neither, authority is `unknown`. The environment describes availability separately. Even a covered request may be blocked.
- A gap breaks continuity. Counts of unknown decisions and unclassified tools help judge coverage. Zero findings cannot establish compliance, task completion, or intent. Each run covers one file and one declared task. Separate child transcripts and remote service logs remain outside the review.

Version 1 accepts regular policies up to 256 KiB, up to 1,000 tool entries, 1,000 change windows and 4,096 rules. The source limit is 64 MiB and 100,000 normalized events, subject to the observer's record limit. The command rejects mixed sessions, ambiguous tool IDs, unmatched results, partial tails, detected file changes and oversized records. Uninterpreted records inside the task appear as gaps. Exit 0 means a report was produced, including when it contains findings. Usage and policy parsing errors return 2. Source and analysis failures return 1.
