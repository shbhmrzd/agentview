# Trace explorer

Follow a recorded task across providers, from the first request to a tool error, a second attempt and the final answer. The explorer reads one local [OpenTelemetry JSON export](https://opentelemetry.io/docs/specs/otlp/#json-protobuf-encoding) at a time. It works without an agent account or a running collector.

## Try the two-provider example

From a source checkout with Go 1.25+ and Make installed, run

```sh
make build
./bin/agentview serve --traces-only --listen 127.0.0.1:0
```

Open the URL printed by AgentView. This mode serves the viewer on loopback with session discovery and session APIs disabled. If you already use the session dashboard, choose **Trace explorer** in the sidebar to open a separate tab. That leaves your existing observer running.

![Synthetic trace of an OpenAI agent delegating a build investigation to an Anthropic agent. The selected read fails and a separate linked attempt succeeds.](images/trace-explorer.png)

1. Start at **Read build log**. The arguments requested `test.log`. The tool returned a 404. This explains a missing artifact, but the failing test still needs a diagnosis.
2. Choose **Linked from · Retry with correct path**. This read used `unit/test.log`. The test applied a 10% discount to 1,000 cents, got 900 and expected 800.
3. Select **Compare expectation**, then **Answer the developer**. The two responses agree on the discrepancy. No corrected run is recorded. A useful diagnosis can include a failed tool and leave the fix unverified.
4. Choose **Start replay**. Use **+** or the slider's arrow keys to reveal complete spans, parent first. **Next error** advances to a recorded error in the selected trace. **Show all** restores the full tree.
5. Choose **Download sample JSON** to inspect or modify this synthetic export. Open it again via **Open OTLP file** to see the default metadata view. Enable **Include content on next import** and reopen it to inspect supported text.

## Locate slow work

Open **Where did the time go?** to [break down the selected workflow](wait-analysis.md) and jump to the longest measured calls. Overlapping intervals count once. Uncovered time cannot establish that an agent was idle.

## Check an expected answer

Select **Answer the developer**, open **Check answer** and enter `The fixture passes 10% but the assertion expects 20%.` Choose **Contains** and run the check. The result is **Supported** because the recorded answer includes that sentence. Switch to **Exact match** and try again. The result becomes **Contradicted** because the full answer also recommends a next step. Both verdicts refer to the chosen text rule. Neither can determine factual accuracy or prove a fix.

Checks require opt-in content and a single complete assistant text response on a supported model operation with a recognized stop reason. A missing or ambiguous answer, hidden content, an error, truncation or a tool result gives **Insufficient evidence**. The comparison is case-sensitive and normalizes line endings. Spaces count. Expectations are literal text and never run as code. They stay in the current browser panel and clear on a different selection or reload.

## Compare prompt versions

Use the [Assessment notebook](assessments.md) to compare a baseline and candidate against the same criterion. Check how many examples could be graded before interpreting a pass rate.

## Investigate your own export

Select a single OTLP JSON request containing `resourceSpans[].scopeSpans[].spans[]`. The explorer does not accept binary protobuf, NDJSON, native agent transcripts or a live stream. Use [Investigation](unified-investigations.md) on the session dashboard to follow explicit span links across traces and check native evidence alongside an export.

The trace selector lists errors per trace. Use **Recorded connections** to follow an explicit parent or span link, even when a link opens a different trace. A link alone cannot tell you whether a parent actually read a reply. **Source evidence** gives the array position, full trace and span IDs and timestamps. Rows are ordered by hierarchy, then siblings by recorded start and ID. Replay reveals whole records, including their recorded outcomes, in this display order. It cannot reconstruct what the agent knew at a given instant.

### How to interpret timing

- The recorded window covers eligible spans from the earliest known start to the last known start or valid end. It includes gaps. It is unknown without a complete interval or when clock declarations conflict.
- Tool overlap counts each period when two or more timed `execute_tool` spans intersect once. The example tools overlap from 1.21 s to 1.88 s, or 670 ms. This requires comparable source clocks. Skew, missing spans and timing gaps can change the result.
- Timing and tool counts exclude inherited, replayed and uncertain work. The inspector still shows the original timestamps. Provider and status counts cover all loaded spans in the selected trace.
- See [Where did the time go?](wait-analysis.md) to distinguish concurrent calls from explicitly declared finish-to-start dependencies.
- Totals cover the selected trace even when replay reveals only part of the tree. Input and output tokens are shown per span to avoid double counting across nested calls. No cost or time saved is inferred.

### Import and privacy boundaries

The file is read in this tab. No raw file is uploaded or saved by AgentView. Reload to discard the view. On import failure the previous view stays open with a warning. Treat even metadata such as IDs and timing as sensitive. Content opt-in applies to one import and is independent of the session dashboard's `--include-content` flag.

- Mapping v1 reads recorded IDs, span links, integer status codes, timestamps, recognized provider and operation labels and available token counts. Provider comes from `gen_ai.provider.name` or the older `gen_ai.system`. No relationship is inferred from a prompt, model name, path or time.
- Opt-in adds names, models, tools, supported user and assistant text from `gen_ai.input.messages` and `gen_ai.output.messages`, and arguments and results from `gen_ai.tool.call.arguments` and `gen_ai.tool.call.result`. See the [GenAI attribute registry](https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/). Exporters vary. An absent field does not establish an absent action.
- Limit each file to 8 MiB. The viewer considers the first 500 distinct trace/span ID pairs and up to 64 distinct links per span. Matching duplicate records collapse. Conflicting records sharing an identity are excluded. File and trace coverage notes flag known omissions. Supported input and output previews stop at 8,192 characters each. A status of **OK** alone cannot establish task correctness.
