# Investigate a workflow across providers

When a test fails and another agent investigates, you can inspect both native transcripts and the recorded trace from one place. The **Investigation** panel is part of the session dashboard. It works with synthetic data and requires no agent account.

![A failed Codex test and its Claude Code review in one investigation](images/unified-investigation.png)

## Try the two-session investigation

From the repository root, after installing Go 1.25+ and Make, run

```sh
make build
CODEX_HOME="$PWD/testdata/unified-demo/codex" \
CLAUDE_CONFIG_DIR="$PWD/testdata/unified-demo/claude" \
./bin/agentview serve --include-rovo=false --include-content --listen 127.0.0.1:0
```

Open the printed URL and choose **Investigation** in the sidebar. Choose **Include trace content on next import**, click **Open OTLP file** and select [workflow.json](../testdata/unified-demo/workflow.json) from the example directory. All six recorded operations should link to two sessions even if the time filter hides them.

1. Select **Run TestRetryDelay → Inspect tool call**. Codex ran a test. The request and result have separate source positions. The test expected 500 milliseconds and got 500 nanoseconds.
2. Select **Read retry.go → Inspect tool call**. Claude Code read a function that returns the unscaled number 500 as a Go duration. This call succeeded. Both agents used the same call ID.
3. Choose **Open session** to read the review in context. Reopen **Investigation** and choose **Answer the developer → Trace evidence**. The response recommends multiplying by `time.Millisecond`. The recorded workflow has no successful rerun.
4. Use **Clear** to forget this import and your pins. Closing the panel preserves the investigation in this tab. Reloading the dashboard clears it.

## Follow a handoff across traces

Choose an operation and open **Recorded relationships**. **Parent** and **Child** follow recorded ancestry within one trace. **Linked span** follows a link declared on the selected operation, and **Linked from** takes you back to a span that references it. Both directions can switch traces within the same file. Check **Trace evidence** for the complete IDs. The trace provider is the provider reported by instrumentation. The session label identifies the local recording application.

Links require the exact trace and span IDs. Selecting a relationship never initiates a native lookup. Use **Inspect tool call** on the destination to check its own request and result. A link alone cannot prove that another agent received a message or acted on a result.

Conflicting or missing destinations stay unavailable. Cyclic parent edges and self-references cannot be followed. The panel shows up to 24 relationships of each type and reports any excess. Metadata-only imports use operation types instead of span names.

## When no trace is available

Select a session and choose **Investigation → Pin selected session**. Close the panel, select another session and repeat. Reopen a pin to compare the original histories. Up to eight pins stay local to the tab. A manual group makes no claim about who called whom. Replaced sources must be selected again.

## What establishes a link?

Use a single OTLP JSON export with the [supported format and limits](trace-explorer.md#import-and-privacy-boundaries). To identify a session, put these string attributes on each relevant **span** in your exporter. When you control the exporter, use the actual native identifiers.

| Attribute | Meaning |
| --- | --- |
| `agentview.source` | AgentView-specific adapter name, such as `codex` or `claude` |
| `gen_ai.conversation.id` | Exact native session ID for that adapter |
| `gen_ai.operation.name` | Use `execute_tool` for a native tool lookup |
| `gen_ai.tool.call.id` | Exact call ID within that session for lookup |

The adapter name identifies the recording application. It is independent of the model provider. The importer accepts non-placeholder identifiers up to 256 visible ASCII characters. Unsupported sources, repeated declarations and ambiguous sessions stay unresolved. A parent span or a shared project cannot substitute for these attributes. The panel counts session links independently of whether any corresponding tool result is verified.

**Inspect tool call** reads only the selected, already observed Codex or Claude Code transcript. It verifies a single request and paired result in a stable generation. Ambiguous IDs, incomplete records, a changed file, inherited work with uncertain ownership and source limits can prevent a match. The scan stops at 64 MiB, 100,000 events or a 15 second deadline. After an append, wait for observation to catch up and recheck. This operation does not read tool calls from Rovo snapshots.

The trace stays in the browser. Opening it authorizes local identity matching. An explicit lookup sends the dashboard source identity, generation and a digest of the call ID to the local observer. Trace payloads and raw call IDs are not sent in this request. Session IDs and trace IDs can still be sensitive. Native payloads require `--include-content`. Showing trace payloads additionally requires the one-import content option.

A matching declaration is evidence of what an exporter recorded. Inspect the native records before trusting its account of a handoff. A mismatch in outcomes is shown explicitly. No commands or agent actions run.
