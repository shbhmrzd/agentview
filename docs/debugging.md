# Debugging coding-agent sessions

AgentView helps answer questions about recorded work: what a tool was asked to do, what it returned, which child source is linked to a delegation, and what was said afterward. It reads supported local session files without installing an SDK in your application or taking over the agent process.

Start with the [README quickstart](../README.md#open-the-dashboard). Use `--include-content` to inspect prompts and payloads; those fields are hidden by default. The browser supports Claude Code and Codex. A conversation may contain several sources, so select the relevant agent before searching its history. Search session scans that selected source, not every agent in the family.

See [Replay coordination](coordination-replay.md) to reveal one transcript step by step and inspect launch receipts, results and later actions.

## Try the demo

With the installed binary, run this from any directory. For a local build use `./bin/agentview` instead of `agentview`.

```sh
agentview serve --demo
```

Open the complete URL printed in the terminal. **Synthetic demo** starts in **All history** on an available loopback port. Only `--listen` can be combined with `--demo`. The dashboard reads two bundled samples with content visible from a private temporary directory, removed on normal shutdown. It does not discover personal sessions, run the recorded commands or contact a model.

1. Select **Investigate the failing discount test…**. Its **Agent tree** contains the main agent and `pricing_review`.
2. Open **History** for the main agent. Select **Failures** and click **Search session**.
3. Expand the `exec_command` result. It records exit code `1` and `got 900 cents, want 800 cents`.
4. Expand **Matched input payload** to see `go test ./...`. **Open full request** opens the matching request in a fresh history search; **Find result** takes you back to its result. Expand that result again and use **Find following reply** to read the parent's next recorded response.
5. Open **Agent tree**, expand `pricing_review`, then **Recorded spawn request & result**. The input shows the review instructions. The result contains a child reference. **Open linked child →** opens the reviewer's source.
6. Read the reviewer's finding: the test supplies a 10% discount while expecting 20%. Click **Find parent follow-up** beneath that answer (or the child's latest-reply preview in Agent tree). The parent history shows the same answer recorded from the reviewer, followed by the parent's response. **Back to child answer** returns to the matching child text. There is no successful rerun in this example, so the trace does not establish a fix.

The demo is historical. To try live observation, start AgentView against your normal agent directories and continue a session in the agent's own application. Stop the demo with Ctrl-C when finished.

## Follow a failure

![A failed command, delegation, launch receipt, matching success and possible completion claim in a synthetic Codex session](images/failure-trail.png)

1. From **Needs attention**, choose **View failures** beside the Claude Code or Codex agent you’re investigating. You can also start in **History**, including the discount-test demo above.
2. Choose **What happened next** on the failed result. This reads the selected source again and checks that the same failure is still there. If it changed, refresh history and select a current finding.
3. Select a step to compare the request, result, time and available provenance. **Reload evidence** starts a fresh read after new activity. Press Escape to return to the same failure.

| Question | Evidence to look for |
| --- | --- |
| Did the same action succeed later? | Compare attempts with the same tool and exact recorded input in the same task. Look at the last paired result. A narrower test run and a different command are separate actions. Even an identical call can run against a changed workspace. |
| Did another agent take over? | A later delegation shows a request. A launch receipt can identify a child. **Open child history** follows a validated link. A completed Claude return shows an answer was recorded. Review the parent’s next actions to see what it used. |
| Did the agent claim it was done? | With content enabled, AgentView checks explicit standalone replies such as “Done.” against supported test evidence in that task. A separate passing check can leave the original failure unexplained. |
| What if the failure came from a hook or API? | Inspect later replies or delegation records. These failures lack an exact tool request for retry matching. |

The trail shows source order. It cannot tell whether a later action was caused by the failure. A new user message, turn boundary, agent communication or compaction can end the comparison. A retry label describes a recorded tool outcome. Use **Verification** to check test coverage and workspace revisions.

### Privacy and limits

On demand, the local observer compares complete recorded inputs up to 256 KiB. The browser receives opaque comparison tags unique to that read. These reveal which requests match, even when their contents are hidden. The same request gets a different tag on the next read. Only content-enabled sessions show captured text, check completion statements or link to a confirmed child.

The read stops after 25 history pages or a 16 MiB serialized-event budget. Missing evidence, ambiguous pairings, partial reads and replayed context can make the result inconclusive. If the selected failure is beyond the read limit, inspect the paged history directly. The trail never runs commands, changes review state or controls an agent.

## Trace a failure across agents

A main agent says “All tests passed.” One worker retried successfully. Another still has a failing test. Use the **Failure tree** to see which answers reached each parent before it made a claim.

![A failed delivery check, its path through checkout to the main agent, and a separate worker’s successful retry](images/failure-tree.png)

### Try the four-agent example

From the repository root, run the following commands. This uses only the synthetic Codex files in `testdata/failure-tree`.

```sh
make build
./bin/agentview serve --agent codex --dir "$PWD/testdata/failure-tree" --include-content
```

1. Open the printed local URL. Select **All history**, choose **storefront**, then **Agent tree → Failure tree**. To start with a specific failure instead, expand it in **History** and choose **Trace across agents**.
2. Select the **delivery** failure. Compare the output of `go test ./cart` with the main agent’s claim. The failing test charged a delivery fee at the free shipping threshold.
3. Follow **delivery → checkout → Main agent**. At each step, compare the delegation, launch receipt, child answer and return. Select **Inspect claim** to read the original statement with its source details.
4. Select **review**. Its last matching retry succeeded. Both workers ran the same command, but this pass only describes the review worker’s run. Check the workspace revisions and rerun the failing test on the intended revision before relying on the claim.

Press Escape to return. Stop the example with Ctrl-C. To inspect local Claude Code and Codex histories, use `./bin/agentview serve --include-content`. This allows the local dashboard to read messages and tool payloads, which can contain secrets. In the Mac app you can also [reveal one source temporarily](desktop.md#reveal-session-content).

### What the path establishes

- **Possible claim conflict** means a supported test failed with no matching success in its task, and a chain of matched answers and returns leads to an explicit completion statement in an ancestor’s launch task. The warning is a reason to review scope. The returning agent may have summarized or omitted the failure.
- **Launch receipt only** identifies a worker. Without a matched return, a timestamp cannot establish that the failure preceded a parent’s statement. A missing link keeps the rest of that path uncertain.
- **Matching retry succeeded** applies to the exact recorded input in the same worker and task. A sibling or parent can have a different workspace. Later tasks, ambiguous requests and interrupted comparisons can leave the outcome unknown.

Codex can link multiple levels through native parent IDs, unique launch receipts and structured final answers. Claude Code supports direct children where the transcript layout and a unique launch identify the worker. A completed Claude return also needs a matching final answer to establish order. Shared session IDs and directory names alone cannot establish deeper Claude ancestry.

The tree reads only on demand. It prioritizes the selected agent’s path, then follows other verified branches. One investigation allows 32 agents, 48 child read attempts, 10,000 events and 32 MiB of serialized events. Each source also has the single-source read limits above. The view shows up to 128 failure records, taking recent failures from each agent in turn. Open a specific older failure to include it. Branch counts include descendants, so adding parent and child counts double-counts failures. Review **coverage gaps** for skipped records, unsupported launches and missing or ambiguous sources. If the family changes, choose **Reload evidence** for a fresh read.

## Find why a tool or test failed

**Question:** “The agent said it finished, but a test or command may have failed.”

1. Find the conversation by project, request excerpt or session ID. Select the main agent or child that ran the command, then **History**.
2. Choose **Failures** and click **Search session**. The event filter alone applies to the displayed page; Search session scans through the source's initial file boundary. Use **Next page** when more matches are available.
3. Expand a result and read its outcome basis: an explicit provider error flag or a supported process-exit envelope. Inspect the result text and **Matched input payload**. Use **Open full request** when the carried input excerpt is clipped.
4. Use **Find following reply** to inspect the next recorded assistant message after that result. A sentence saying “done” is separate evidence from the command's exit status.
5. Expand **Record provenance** for the native record type, call ID, source path and byte range. **Clear session search** returns to chronological history.

This can reveal a wrong argument, working directory, failing assertion, or failure that the later reply did not explain. An empty Failures search does not prove success: unsupported tool formats, absent records and unknown outcomes can hide evidence. Check **Metrics**, **History coverage** and **View diagnostics** when results look incomplete.

## Understand a delegated task

![A parent asks pricing_review to explain a failed discount test. The tree shows the instructions, launch receipt, tool counts and the child’s diagnosis.](images/agent-delegation.png)

In this sample, the launch receipt identifies `pricing_review`. The child's reply explains the disagreement between the 10% input and the 20% expectation. To check whether the parent received that diagnosis, follow the return back into the parent trace.

1. Open the conversation's **Agent tree** and expand the child.
2. Open **Recorded spawn request & result** when available. Compare the delegation instructions with the launch receipt. A receipt may contain only a child ID or path. Check the child's latest reply and its source before drawing conclusions about the work.
3. Choose **View tools** to search the child's trace for calls and results. Check unknown outcomes and coverage warnings alongside failures. A tool can fail during a successful diagnosis. **Open trace →** shows messages as well. Use **History** for earlier records or **Live activity** for newly observed work.
4. On a Codex or Claude child's answer or latest-reply preview, choose **Find parent follow-up**. For Codex, AgentView searches the parent's source for a native agent message with the child's recorded ID (or unique task path), the parent as recipient, and the exact full answer text. It also recognizes the native `FINAL_ANSWER` wrapper when its sender/recipient header agrees with the structured message and its payload matches exactly. For Claude, it requires a uniquely paired completed Agent/Task result with the child’s native agent ID and the exact answer in both completion metadata and returned text. It also links native Claude background completion notifications to the previously paired launch for the same child and call ID. Launch acknowledgements and user-written notification lookalikes do not count as answers. It shows the original return and up to three following assistant/tool records in parent source order. The next step may be a tool call rather than a prose reply. **Back to child answer** returns to the originating answer text. Cross-source jumps clear inventory filters that would hide the destination.
5. For unsupported returns, use **Coordination → Search session** in the parent's trace to inspect recorded communication manually. Unrecognized Claude notification/hand-back frames, Codex wait-result envelopes, transformed/split text and messages without the required identity evidence are not yet matched by this shortcut.

Matching needs `--include-content`, a complete captured answer, and unique parent/child source identities. Display excerpts can be shorter than the answer: matching uses a fingerprint of the full decoded text, never just the excerpt. Fingerprints are absent in metadata-only mode and redacted exports. Identical answers may match more than one return; all matching returns remain visible without selecting a unique emission. The navigation window stops at another incoming message, a turn boundary, compaction or an unreadable record, and may contain no subsequent action. Missing matches do not establish that the parent ignored the result. Search reads frozen, paged source history, including records outside the live buffer; use Next page when offered.

The tree's first-request and latest-reply excerpts are shortcuts. A first request may include copied context, and a latest reply may be progress rather than a final answer. Missing or ambiguous spawn links remain gaps. AgentView does not establish that a message was delivered or that the parent used a child's result.

## Find the session that is changing now

**Question:** “I have several agent windows open. Which conversation is receiving updates?”

1. Leave `agentview serve --include-content` running against your normal directories.
2. Continue the session in Claude Code or Codex. In AgentView choose **New activity (2 min)** or click the activity count.
3. Open the conversation. For a family, inspect the activity label on each tree node to find the member with new records. Select that source and choose **Live activity**.

**New activity** means appended conversation events were observed. **Recent file activity** can mean only that a file changed or was discovered. **No recent updates** cannot distinguish a stopped process from an agent waiting or working silently. Keep using the native agent application for approval prompts, interruptions and process state.

## Investigate repeated work or context changes

**Question:** “Why did the agent repeat a command or lose track of earlier work?”

1. In **History**, choose **Tools**, enter a distinctive command or argument in the trace search field, then click **Search session**. Compare requests, results and source positions across the matches.
2. Use **Open full request** and **Find following reply** around suspicious calls. If an ID is reused, the correlation warning matters; do not assume the nearest displayed result belongs to the request.
3. Clear the search, choose **Context changes**, and click **Search session** to locate supported compaction markers. Return to chronological history to inspect nearby messages.
4. Check **Metrics** for recorded usage and tool counts as supporting context. Counts do not establish how much work was necessary, exact billing, or the active contents of the model's context.

This helps collect evidence for a repetition or context-loss hypothesis. A compaction marker alone does not prove why the agent changed behavior, and AgentView cannot reconstruct every discarded or rewritten record.

## Recover an incomplete investigation

| What you see | What to do |
|---|---|
| Old events missing from Live activity | Open History. Live activity keeps a bounded recent buffer. |
| No search match on the current page | Click Search session to scan the selected source. Check whether the work belongs to a child source. |
| No new append in History | Use Live activity, or Refresh history for a new initial boundary. Existing history reads exclude later appends. |
| Expired cursor or a source that changed/became unreadable | Restore the source if necessary, then use Refresh history. The UI preserves the displayed page; the old cursor may no longer be usable. |
| Transient fetch failure with Next page offered | Retry Next page. Follow the displayed recovery action. |
| Unknown result or missing request/child link | Inspect provenance and diagnostics. A missing record, unsupported format, reused ID or evidence limit may prevent a match. |
| Oversized record diagnostic | The default record limit is 1 MiB. If needed, restart with a larger `--max-record-bytes` (up to 16 MiB) and read history again. Larger limits require more memory; the source file is unchanged. |

## Share evidence with a maintainer

**Export redacted evidence** downloads structural JSONL for the selected source: provider, timestamps, outcome evidence, usage and aliased references. It omits prompt text, payloads, titles, paths and raw diagnostics. Check the final coverage record; a false or missing completion footer means the export is incomplete.

Review even a structural export before sharing: timestamps and usage can still be sensitive. Include the AgentView/provider versions, operating system, reproduction steps and what you expected to see. For a content-parsing bug, write a minimal synthetic example rather than uploading the real transcript. See [contribution guidance](../CONTRIBUTING.md#bug-reports-and-fixtures).

The export currently covers one source and has no import/viewer workflow. It is supporting evidence for a report, not a portable replay of the full agent family.
