# Review goal drift and authority

Use `agentview audit` to reconstruct recorded work or to compare a task against your own rules. The command reads local files without contacting an agent or service. It never executes transcript commands or changes permissions.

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

Text shows up to 12 requests. In a long session it prioritizes rejected or unresolved decisions, then delegations and requests for elevated access. JSON returns every call in request order with positions, decision sources, settings and gaps. Use `--include-content` only on a private screen or in a private file. It adds tool names and previews of up to 240 Unicode characters per instruction or assignment. These may contain secrets. Tool result bodies and other arguments stay out of the report. All modes run locally.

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
