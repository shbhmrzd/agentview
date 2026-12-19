# Where did the time go?

Open [Trace explorer](trace-explorer.md) and expand **Where did the time go?** above the waterfall. The breakdown covers the whole selected trace, including steps hidden by replay. Opening a [redacted branch](trace-bundles.md) limits it to that branch.

## Investigate the built-in example

The demo covers 4.8 seconds. The three tool calls last 830 ms, 850 ms and 530 ms. Adding them gives 2.21 s, but the first two intersect for 670 ms. Their combined coverage with the third call is 1.54 s.

| What was recorded at a given instant | Time |
| --- | ---: |
| Exactly one tool call, excluding recognized wait calls | 870 ms |
| Exactly one model call | 2.33 s |
| Exactly one named wait call | Unknown |
| Two or more calls, including nested calls | 670 ms |
| No measured tool, model or wait call | 930 ms |

Choose **Longest tool call**. This reveals **List artifacts** in the waterfall. Expand **Source evidence** for both timestamps and the source record. Use the two examples at peak overlap to compare it with **Read build log**. The overlap tells you that their recorded intervals intersect. It cannot tell you whether the parent blocked on either call.

## Interpret the numbers

- Each slice of the window counts once. Two simultaneous ten-second calls cover ten seconds. A call ending at the exact instant another begins contributes no overlap. A complete zero-duration call stays zero.
- The recorded window runs from the earliest known start to the last known start or valid end. Without a complete interval it is unknown. Missing or reversed ends contribute no measured duration. An unknown category has no complete call to measure. A value of zero can mean all its measured time overlapped other calls.
- Model calls use the recorded operations `chat`, `text_completion`, `generate_content` or `embeddings`. Tool calls use `execute_tool`. Parent agent and workflow intervals can bound the window. They never add another layer of call time.
- **Named waits** require the exact recorded tool name `wait_agent` or `collaboration.wait_agent`. Metadata-only imports and redacted branches lack tool names. Those calls remain in the tool category. Names and payloads are never inferred from other text.
- When recorded, the combined time covered by named waits includes their overlaps once. It is already in the breakdown. A wait can time out or fail, and even a successful tool call cannot establish which work the caller needed. A gap can contain logging, scheduling, uninstrumented work or missing records. Call durations include overhead.
- The waterfall, window, tool counts and overlap use the same [work-origin rules](efficiency.md) as efficiency analysis. The span attribute `agentview.work.origin` can mark `current`, `inherited` or `replayed` work. Inherited, replayed, invalid or dropped declarations, missing parents and parent cycles exclude the affected spans and their descendants. An absent declaration alone cannot distinguish copied work. Excluded rows keep their original source evidence.
- The waterfall counts each eligible tool span. The efficiency comparison uses terminal tool operations to avoid summing nested tool durations twice.

Original source clocks use Unix timestamps. Time comparisons in the waterfall assume alignment unless invalid or conflicting clock declarations prevent them. A child outside the parent's interval can indicate skew or asynchronous work. Redacted branches contain relative whole milliseconds without dependency, clock or origin declarations. Excluded intervals have no offsets, and replay can count their tool records without timing them.

## Follow a recorded dependency

Open [the synthetic dependency example](../testdata/dependency-path.synthetic.json) with **Open OTLP file**. Leave content off. Expand **Where did the time go?**

1. Compare the 12.5 s recorded window with 10 s of overlap. Two ten-second tool calls began after a one-second planning step. A one-second summary began 500 ms after both tools finished.
2. **Longest measured dependency path** shows 12 s. Both paths tie. The planning and summary steps each count once. The gap contributes to elapsed time, with no evidence assigning it to a particular call.
3. Choose **Step 3**. Two **Requires finish of** links show the inputs to this join. Follow either to inspect its source interval.
4. Select the last span. Its source duration is 48.9 s. Its inherited parent excludes both from timing. Their records remain available for inspection.

### Optional exporter annotations

These are AgentView conventions on an OTLP JSON export. The exporter must know the clock relationship and required ordering. Ordinary links, parentage, status codes and observed timestamp order supply neither guarantee.

| Location | String attribute | Meaning |
| --- | --- | --- |
| Each participating span | `agentview.clock.domain` | One identical, case-sensitive clock group across all participants. Only a file-local number remains after import. |
| Each required link on the dependent span | `agentview.dependency.kind` equal to `finish_to_start` | The linked predecessor must finish before or at this span's start. Multiple marked links require all predecessors. |

Use a non-placeholder clock identifier of 1–64 ASCII letters, digits, periods, underscores, colons or hyphens. Use a distinct identifier for each clock domain. Neither file-local group numbers nor exporter declarations independently verify synchronization.

The viewer measures the longest sum of recorded durations from a source to a sink among the declared dependencies in the selected trace. It compares nanoseconds before rounding. It omits gaps and ignores spans disconnected from those declarations. It shows how many loaded spans participate, one path when several tie and up to eight step buttons. Longer paths show the first four and last four steps.

**Critical path unavailable** explains missing evidence. The viewer withholds this measurement when any involved span lacks a comparable clock or valid interval, extends outside its parent, is excluded or belongs to another trace. Cycles, conflicting times, duplicate or incomplete links, malformed declarations and omitted import records also prevent measurement. Even a measured path cannot establish all blocking time, successful completion or end-to-end causality. Missing instrumentation can change the answer.

The importer considers up to 500 distinct span identities and 64 links per span. Identical records collapse and conflicting records for the same identity are excluded. Consult **Coverage notes** for import gaps.
