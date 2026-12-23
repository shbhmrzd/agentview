# Review goal drift and authority

Use `agentview audit` to investigate one task in a Claude Code or Codex transcript. You provide the task boundaries, tool roles and decisions in a separate local policy file. The command reads the two files without contacting an agent or service. It never runs commands from a transcript or changes permissions.

## Try the example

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
