# Save and replay a redacted trace branch

Use a branch to show a teammate how a tool error, a linked retry and a delegated task fit together, without sharing the prompts or results. A branch contains structural evidence from [Trace explorer](trace-explorer.md). The viewer reads and writes it in the browser. AgentView never runs the recorded tools or sends the file anywhere.

## Try it with the demo

From the source checkout, run

```sh
make build
./bin/agentview serve --traces-only --listen 127.0.0.1:0
```

To reproduce the example in a public issue, attach [the synthetic review branch](../testdata/trace-branch.synthetic.json). Choose **Open branch** in the viewer to inspect it directly, or follow these steps to generate the same file.

1. Open the printed URL and choose **Review test failure**. This is the parent of the failed read and its retry.
2. Select **Preview branch** in **Span details**. The preview includes five of the eight loaded spans. Three spans are outside the selection, including the parent of this branch. The link between the two reads stays inside.
3. Inspect the exact JSON. **Cancel** or Escape closes the preview. **Save branch** downloads `agentview-branch.json`.
4. Choose **Open branch** and select that file. The error is now **span-002**. Follow **Linked from · span-004** to the second read. In this example the overlapping tools still account for 670 ms.
5. Use **Start replay** and the arrow keys on the slider to reveal the recorded spans. Select **Return to demo** to inspect the original names and arguments again.

Selecting just **Read build log** instead produces a single span. Its incoming link is counted as omitted because the retry is a sibling. Select their common parent to keep both.

## Read the coverage notes

- **Scope.** The selected span and all its loaded descendants in the same trace are included, even those hidden by the replay slider. Only recorded parent links expand the selection. The excluded span count covers all other loaded spans, including other traces in the same import. AgentView refuses to start a branch on a parent cycle.
- **Boundary.** The file flags a missing, invalid or excluded parent. It counts recorded links crossing the boundary in either direction, including links to missing targets. Links between included spans survive. Parent and link references use zero-based positions in the saved array.
- **Original import.** Skipped records and collapsed duplicates have separate counts. The file records whether the importer raised warnings, without their text. Unreadable groups, truncated fields, excess links and work missing from the original export may leave additional gaps. The viewer cannot verify completeness or authenticity.
- **Timing.** Offsets start at the earliest eligible start in the selection. The exporter withholds both offsets for [excluded spans](wait-analysis.md) and all offsets when clock declarations conflict. Each offset is truncated to whole milliseconds, so short intervals may appear as zero and overlap may change. Offsets beyond 30 days and incomplete or reversed intervals can leave timing unavailable. Clocks may differ across providers.

## Review before sharing

The version 1 file keeps recognized provider and operation categories, statuses, connections, relative times and coverage. Other categories become `unknown`. The file omits work origin, dependency declarations and clock domains. Replay counts included tool records, even when their times were withheld. A link in replay cannot establish a dependency. Raw identifiers, absolute timestamps, names, paths, model labels, token counts, payloads, session references and answer checks are excluded even if you enabled content for an OTLP import.

**A workflow can still be recognizable from its providers, timing and structure.** Inspect the preview before sharing the downloaded file. The browser may retain the file in its downloads folder. A branch cannot restore the original content, run answer checks, identify a native session or create another branch. Reopen the original OTLP export to change the selection.

**Open branch** accepts one version 1 AgentView branch JSON file up to 256 KiB with at most 500 spans and 64 links per span. **Open OTLP file** accepts the original trace format. If a file fails validation, the previous view stays in place.
