# Compare work behind two answers

Use **Compare trace efficiency** in the [assessment notebook](assessments.md) when you have two traces for the same task. A shorter trace might finish with an incorrect answer. The comparison keeps the recorded measurements next to the verdict for the chosen criterion. It cannot verify the workspace revision or the factual correctness of a passing response.

## Follow the evidence

1. Open a single OTLP JSON export with **Include content on next import** enabled. Select one answer in the first trace. Save a criterion under **A · Baseline**.
2. Use the evidence links to open the corresponding answer in the other trace. Choose **Reuse criterion**, check the task, judge and expectation, then save **B · Candidate**.
3. Expand **Compare trace efficiency**. Check the graded pair count and the number of supported criteria for A and B. If there are several eligible tasks, choose one. Select **Supported** or **Contradicted** to revisit an answer.
4. Expand **A · Source spans** or **B · Source spans**. Each button opens a contributing or excluded span. Look at the original source evidence, timestamps and tool results before interpreting the comparison.

The denominator counts assigned task IDs, including tasks without two comparable grades. Each side must have exactly one graded answer for this task with identical rubric version, criterion, judge and expected text. The two traces must be distinct and each may have only one assigned, non-excluded answer. **Tasks outside comparison** gives the reason for each gap. The notebook separately reports unreviewed, insufficient and explicitly excluded calls.

The measurement scope is the whole loaded trace, including work after the selected answer. Assigning a grade to one call does not establish the purpose of every span. A notebook exclusion removes a grade from consideration. It does not remove the recorded work from the trace. Cross-trace links never expand the scope. Duplicate records collapse before analysis and import omissions remain visible.

## Read the measurements

| Row | What it measures |
| --- | --- |
| Elapsed | Latest end minus earliest start, including gaps and overlap. Requires complete intervals, coherent parent timing and comparable source clocks. |
| Tool sum | Durations of terminal tool operations added individually. Overlapping calls can exceed elapsed time. Missing or invalid durations leave this sum unknown. |
| Failed calls | Recorded errors among model and tool calls with explicit OK or error status. Unset statuses remain unknown. A tool error never determines the answer verdict. |
| Possible retries | Named tool calls linked to an earlier failed call of the same provider and tool. Complete, ordered intervals are required. The link cannot prove intent. |
| Repeated reads | Additional occurrences of matching recorded arguments for `Read`, `read_file` and `read_artifact` under the same tool and provider. Clipped or missing inputs are ineligible. This does not establish identical file content or wasted work. |
| Tokens | Reported input, cache reads and output per provider and model. The coverage fraction counts available per-operation values over terminal model calls. Missing values remain unknown. |

A terminal operation has no nested operation of its own category. Model operations include chat, generation, text completion and embeddings. Agent and workflow wrapper counters stay out of totals. Unknown provider or model labels cannot establish comparable units. A dash marks a unit unavailable on that side. A question mark marks an unavailable total. Cache reads are a subset of input under the [OpenTelemetry GenAI conventions](https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/). They are never added again. Source rows retain the recorded readings for an unknown provider or model. Missing identities prevent combining readings. No prices, bills or savings are inferred.

### Optional exporter annotations

Standard span-level `gen_ai.usage.input_tokens`, `gen_ai.usage.cache_read.input_tokens` and `gen_ai.usage.output_tokens` use nonnegative integer counts. AgentView also recognizes two optional span-level string attributes for exporters that carry session history or snapshots.

- `agentview.usage.basis` accepts `incremental` or `cumulative`. Without a declaration the standard counters are treated as operation-local. Cumulative readings are visible individually. They never contribute to sums or inferred deltas, including after a reset.
- `agentview.work.origin` accepts `current`, `inherited` or `replayed`. Inherited or replayed work, invalid declarations, unresolved parent references and their descendants are excluded. Without this annotation the importer cannot identify work copied under new span IDs. Dropped attributes make the affected origin uncertain.

These annotations are specific to AgentView. This comparison cannot reconstruct a native cumulative session counter, infer ownership from prompt similarity, or estimate activity omitted by an exporter. Keep the export local. Evaluations, argument comparisons and the derived report stay in the current tab.
