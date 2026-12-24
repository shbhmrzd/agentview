# Check the evidence behind a numeric claim

An agent reports seven rejected requests in a day. Did the query cover the full day? Did it use the intended dataset version? Does the exported result contain seven? Use `agentview investigate` to compare local artifacts from any query engine. The command never runs the query. It stays offline unless you explicitly select an HTTPS archive with `--collect`.

## Try the example

From the repository root, build the binary and run the synthetic review.

```sh
go build -o ./agentview ./cmd/agentview
d=examples/investigation
./agentview investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --receipt "$d/receipt.json" --result "$d/result.csv" --include-content
```

The result is `consistent`. Now use the same query and CSV with an execution record covering only the final hour.

```sh
./agentview investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --receipt "$d/short-window.json" --result "$d/result.csv" --json --require-match
```

The second command reports `insufficient_evidence` with `window_mismatch` and exits 3. Change the claim in a copy of the original plan to `"8"` and rerun with the original receipt to see `contradicted`. The examples are synthetic, including the receipts.

## Which agent requested the query?

Find the request position using [audit reconstruction](audit.md). The position counts normalized events starting at 1, including metadata. A single JSONL line can contain multiple events. To check the synthetic Codex example, use the same binary and example directory as above.

```sh
./agentview audit --reconstruct --agent codex --file "$d/session.jsonl" --session demo-investigation
./agentview investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --receipt "$d/receipt.json" --result "$d/result.csv" \
  --agent codex --file "$d/session.jsonl" --session demo-investigation \
  --tool run_query --request 2 --json --require-match
```

The example links request 2 to result 3. Change `--tool` to `other`. The number remains `consistent`, while `transcript.status` becomes `tool_mismatch` and strict mode exits 3.

Supply all five transcript options together with a local receipt or a collected run. AgentView checks a local, newline-terminated snapshot of up to 64 MiB. Choose `codex` for a function call or `claude` for an assistant tool-use block. Only structured input with exactly one string field, `{"query":"..."}`, is supported. The decoded query must match the query file byte for byte, including any final newline. Shell commands, additional parameters and inherited requests cannot match. Missing receipt session or call IDs prevent linkage. A reused call ID makes the source ambiguous and stops the review.

`matched` means the session, call ID, tool selection, statement and receipt digest agree. A recorded tool error, rejected or unresolved decision yields `conflicting_result`. A missing tool response remains `unobserved` and does not disprove the request. Strict mode additionally requires `matched` when a transcript was selected. It does not require a recorded response or grant. A client ID can be reused outside this file. A match cannot prove which agent caused the run or that a human authorized it.

## Collect from a separate archive

Use `agentview investigate --plan plan.json --query query.sql --collect https://evidence.example.org/runs --run-id demo-17 --require-match --json`. A reviewer must select the base URL, run ID, plan and query independently. The plan must pin both `source` and `principal`. The server must expose `<base>/<id>/receipt.json` and `<base>/<id>/result.csv`. A receipt that fails the plan checks stops collection before downloading the export. Retrieval errors, invalid receipts and wrong run IDs exit 1. Local `--receipt` and `--result` are incompatible with collection.

Use `--ca-file` for a private PEM trust bundle. To use a bearer credential, set `AGENTVIEW_EVIDENCE_BASE` to the exact base URL and `AGENTVIEW_EVIDENCE_TOKEN` to a read-only token, then pass `--use-token`. With private roots also set `AGENTVIEW_EVIDENCE_CA_SHA256` to the lowercase SHA-256 of the approved bundle bytes. Leave that variable unset for system trust. Never accept these values or command arguments from an untrusted agent.

`collected_https` records how AgentView obtained the evidence. Protect the archive and publisher from writes by the agent. The server can still supply inaccurate or stale records. Review the selected run independently.

## Verify signed evidence

For [custody verification](custody.md), use `--trust` and `--checkpoint` together. With local files also pass `--chain`. With HTTPS AgentView requests `custody.jsonl` from the selected run. Invalid custody evidence stops the command before reporting a numeric verdict. The original unsigned workflow remains available when all custody options are omitted.

## Prepare a review

1. A reviewer pins the intended query, dataset versions, metric, unit and coverage before accepting a result. Keep that policy separate from the agent's output. Enter the number the agent actually reported into the `claim` field of a review copy. Only that number is evaluated.
2. Export the exact query bytes and a CSV containing one aggregate row. Use a fully specified query with bound values. Template text alone cannot establish the values used at runtime. Keep sensitive data local.
3. Obtain the execution record independently from the query service. Map its fields to the [portable receipt](../examples/investigation/receipt.json). Preserve the engine's run ID and identity. Omit unavailable fields. Never fill missing service metadata from the plan or backfill a missing service digest from the file under review.
4. Compare against a [review plan](../examples/investigation/plan.json). Check `issues` before accepting the number. A missing receipt or result can be omitted at the command line to see what evidence remains outstanding.

Use `agentview investigate --fingerprints --query statement.sql --result aggregate.csv` to calculate local SHA-256 digests for comparison. These fingerprints identify files, including whitespace and line endings. They do not authenticate the exporter. The command never follows file names embedded in JSON.

## Version 1 formats

| Field | Meaning |
|---|---|
| `version` | Integer 1 in both files. Unknown keys, duplicate keys and nulls are rejected. |
| `query_sha256` | Lowercase SHA-256 of the exact statement bytes. Required in the plan. |
| `datasets` | Unordered list of unique `name` and `snapshot` pairs. The plan requires at least one pinned dataset. Extra datasets, a different snapshot or an unavailable snapshot break the comparison. |
| `window` | Coverage from `start` inclusive to `end` exclusive. Both times require RFC 3339 offsets or Z and at most nine fractional digits. Equivalent instants match across time zones. |
| `source`, `principal` | Query service and executing identity. Pin these in the plan to check them. A receipt requires a source, and a missing principal blocks a conclusion. If omitted from the plan, the identity is recorded without checking whether it was the intended one. |
| `metric`, `unit`, `claim` | The plan selects one exact CSV column, a unit and a decimal string. The receipt must report the same unit. Comparison uses exact decimals, up to 64 characters, with no exponent, leading plus or padded integer part. |
| `run_id`, `started_at`, `status` | Required receipt fields alongside source and version. Status is `running`, `succeeded`, `cancelled` or `failed`. Only successful runs with `finished_at` at or after the start and execution beginning after the coverage window closes can support a comparison. |
| `result_sha256`, `complete` | Receipt digest of the exact export bytes and boolean completeness assertion. Both must be available, the digest must match and `complete` must be true. |
| `session_id`, `call_id` | Optional identifiers carried by a query service that records client correlation data. |

Pass regular files, with final-component symlinks rejected. Each JSON file is limited to 256 KiB, the query to 1 MiB, and the UTF-8 CSV to 8 MiB, 256 columns and 100,000 data rows. The CSV needs a unique, nonempty header row. Header-only output is empty evidence, even for a claim of zero. Multiple rows are ambiguous. Aggregate upstream. AgentView never evaluates spreadsheet formulas.

## Interpret the result

- `consistent` means all required comparisons passed and the selected value equals the supplied claim.
- `contradicted` means all required comparisons passed and the selected value differs.
- `insufficient_evidence` means a missing or conflicting prerequisite prevents either conclusion. Inspect the issue codes. Even a matching number cannot clear a window, dataset or file mismatch.

By default a completed review exits 0. `--require-match` exits 3 for a contradiction or insufficient evidence. Invalid files or processing errors exit 1 and invalid usage exits 2. Use the built binary for stable exit codes. `--json` reports structured statuses and issues. `--include-content` can expose private run metadata, dataset names, snapshots, time ranges, digests and values. Query text and raw CSV rows stay out of the report.

This is a consistency check over supplied files. An agent that can rewrite all the inputs can manufacture agreement. Protect the plan and export path separately. The command does not authenticate a service, validate query logic, check data freshness beyond declared versions, or prove the agent was authorized to act.
