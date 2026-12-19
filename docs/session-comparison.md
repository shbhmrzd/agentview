# Compare two sessions

Select a session and choose **Investigation → Pin selected session**. Close the panel, choose another session, and pin it too. Choose **Compare pins**. With more than two pins, use the left and right selectors to set the order. Reopen the panel or choose **Refresh comparison** for a fresh read. Closing the panel clears comparison results and keeps the pins.

Pick two sources that cover similar work. For example, compare a test failure that required several edits with a second run of the same task.

1. Check the recorded model and reasoning effort for each source. A missing field means the adapter has no value to report.
2. Compare tool names in recorded order. Open the first differing requests and inspect their arguments and results. The same name can hide different commands. An extra early call can shift the rest of the sequence.
3. Check the supporting tool, hook and API failure records. Locate nearby compaction markers. A failed test can be useful diagnostic evidence, and a context change alone cannot explain later behavior.

## Read the coverage before comparing usage

The sequences, failures and compaction markers describe **loaded history**. Each side reads up to 25 unfiltered history pages with a 16 million character budget, or one saved snapshot window. The comparison model accepts up to 10,000 events per side. A page boundary can hide earlier or later steps. Saved snapshots may repeat previous work. An unavailable history means the event counts are unknown.

Model, effort and token counters come from **indexed source metrics**. Their observation boundary may differ from the selected history page. A token difference is the right counter minus the left counter. It describes recorded usage and cannot establish task quality or cost savings.

- Codex input already includes cached reads. Compare cumulative thread counters with the same kind of thread counter, or token-count snapshots with other token-count snapshots.
- Claude Code reports message usage. Input excludes cache reads and writes. AgentView uses the indexed totals with repeated message IDs replaced. Compare these only with Claude Code message totals.
- Missing counters remain unavailable. AgentView withholds differences for incompatible bases, incomplete indexes, shared source identities, forked or inherited work and saved snapshot windows. Even with the same provider, models can tokenize text differently.

See [dashboard metric definitions](dashboard.md) for additional context.
