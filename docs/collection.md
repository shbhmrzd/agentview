# Check a claim against a separate evidence archive

A developer asks how many requests were rate limited yesterday. The agent reports nine. A local CSV says nine and its digest matches the agent's receipt. A separate run archive says seven.

Use `agentview investigate --collect` to retrieve the receipt and export directly from a reviewer-selected HTTPS location. A read-only static file server is enough. The provider can be any engine that has a trusted exporter for the [version 1 receipt and aggregate CSV](investigations.md#version-1-formats).

## Reproduce the discrepancy

From the repository root on macOS or Linux with Go installed, run the local end-to-end test.

```sh
go test -tags integration ./tests/integration -run '^TestCollectIndependentRun$' -count=1 -v
```

The [test](../tests/integration/collection_test.go) builds the CLI, starts a temporary HTTPS server with synthetic data and uses a private test certificate. It makes no calls to an external evidence service. The final negative test deliberately causes a certificate rejection. It leaves system trust settings unchanged.

| Case | Expected CLI outcome |
|---|---|
| Original claim of seven and separate export of seven | `consistent`, exit 0 |
| Claim, local receipt digest and local CSV all rewritten to agree on nine | `consistent` with `supplied_unverified`, exit 0 |
| Same claim of nine checked against the separate export | `contradicted` with `collected_https`, exit 3 |
| Server returns a receipt for another run | No verdict, exit 1 |
| Reviewer has no trust root for the test server | No verdict, exit 1 |

## Publish evidence from a trusted exporter

1. A reviewer controls the expected statement, plan, source, principal, dataset versions and time window. Set `claim` in the review copy to the number being evaluated. Keep the review job, binary, destination, credentials and CA bundle outside the agent's write access.
2. An exporter reads the service's execution record and exact result bytes. Use an immutable, unique run ID from the service. Capture the statement digest from what the service actually ran with bound parameters. Preserve the reported coverage and completeness. Leave unavailable facts absent. Never copy expected values into gaps.
3. Publish the complete export first and receipt last under a new run directory. Protect both against replacement. Use the SHA-256 of the exact CSV as `result_sha256`. Keep archives private as appropriate for the sensitivity of the data. Do not grant the investigated agent publication access.
4. Obtain the run ID separately, for example from a trusted job log. A matching run selected by the agent could omit other attempts. Retrieve the evidence from a reviewer-controlled environment.

For the synthetic example, a server with base URL `https://evidence.example.org/runs` would expose the following resources. Replace the example hostname with your actual archive.

| GET path | Example body | Maximum |
|---|---|---|
| `/runs/demo-17/receipt.json` | [Receipt](../examples/investigation/receipt.json) | 256 KiB |
| `/runs/demo-17/result.csv` | [Result](../examples/investigation/result.csv) | 8 MiB |

Return status 200 and the complete, uncompressed bytes. No redirects, credentials embedded in URLs, query strings, fragments or percent escapes. Use simple ASCII path segments. Run IDs are 1 to 128 ASCII characters starting with a letter or digit, followed by letters, digits, dots, underscores or hyphens.

## Run a review

```sh
go build -o ./agentview ./cmd/agentview
d=examples/investigation
./agentview investigate --plan "$d/plan.json" --query "$d/query.sql" \
  --collect https://evidence.example.org/runs --run-id demo-17 \
  --require-match --json
```

The URL above illustrates the layout. It is not a hosted demo. For authentication and private roots see [collection options](investigations.md#collect-from-a-separate-archive). A bearer token requires explicit opt-in and a matching environment pin. Keep tokens out of command lines. The collector does not use proxy environment variables. It allows 15 seconds per request. The server sees the chosen run path, network metadata and any explicitly supplied authorization. The local plan, claim, SQL, transcript and local files stay on the review machine.

Use the [optional transcript selection](investigations.md#which-agent-requested-the-query) to check the recorded request separately. A request match alone cannot establish who caused a run.

## Read the report

- `provenance` distinguishes `collected_https` from `supplied_unverified`. It describes transport, even when the evidence is insufficient.
- `collection.collected_at` is the review machine's UTC observation time. Execution times and data coverage come from the receipt.
- `collection.result_fetched` stays false when receipt checks already failed. Check `issues` for the reason. Missing results never imply a zero count.
- `--include-content` adds the exact receipt digest and private investigation details. The raw statement, CSV rows, credentials and endpoint are omitted.
- With `--require-match`, contradictions, insufficient evidence and requested transcript mismatches exit 3. Invalid arguments exit 2. Retrieval and processing failures exit 1. A CI job should require exit 0, the expected provenance and the expected review inputs. Run the job from protected code.

## Optional signed custody

Publish a [signed history](custody.md) at `/runs/demo-17/custody.jsonl` for this example. With `--trust` and `--checkpoint`, the collector uses the same HTTPS controls for the history and verifies it against the actual downloaded bytes. Keep the trust bundle and expected checkpoint separate from the archive. Check `custody.status` alongside `provenance`.

## What remains unproven

HTTPS authenticates the selected server under the configured roots. AgentView cannot establish whether its publisher was independent, whether the records are honest or fresh, or whether the reviewer chose the right run. A compromised archive can supply a mutually consistent receipt and result. Signed custody checks those bytes against the independently pinned history. This review checks one scalar claim against one selected run. It does not discover omitted runs, verify the meaning of SQL, attest to authorization or block actions.
