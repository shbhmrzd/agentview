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
- **Critical path unavailable** means the supported data has no verified blocking dependency graph. An explicit parent or span link establishes a relationship. Neither proves that one operation had to finish before the next could start. A cyclic parent chain cannot establish an ordered path.

Original source clocks use Unix timestamps. Redacted branches use offsets in whole milliseconds. All across-span comparisons assume aligned clocks. A child outside the parent's interval can indicate skew or asynchronous work. Timing changes after rounding or omissions are possible. Consult **Coverage notes** for known gaps and duplicate records.

The importer considers up to 500 distinct span identities. Identical records collapse and conflicting records for the same identity are excluded. Different spans with the same content stay distinct. Time alone cannot identify inherited or replayed work. At most five evidence buttons are shown, one per longest measured call category and two examples at peak overlap. The waterfall retains the other loaded spans.
