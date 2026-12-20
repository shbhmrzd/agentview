# Replay coordination

Open **Agent tree**, expand a Codex or Claude Code source and choose **Replay coordination**. The initial view shows the complete loaded prefix. Choose **Start replay** to rewind to the first event. Use **Next**, **Previous**, the slider or the arrow keys to reveal events in source order. Choose a row to inspect its recorded payload and provenance. The replay never executes commands.

## Follow the [discount investigation](debugging.md#try-the-demo)

1. Replay the parent. Select **Failed result** and follow **Request** to see the failing test. With content enabled, confirm that it expected 800 cents and received 900.
2. Step forward to **Launch request** and inspect the review instructions. The following **Launch receipt** identifies a child. Its existence alone cannot tell you whether the review finished.
3. **Open child** opens that transcript outside the replay. This uses the current observed relationship, so it can show work that came after your replay position. The regular tree also offers follow-up matching where supported.
4. In the parent, step through **Recorded agent message** and then **Assistant reply**. These are separate records. A later reply cannot prove that the parent used the review.

## Interpret the evidence

- The replay reads one transcript at a time, with [bounded unfiltered history](repeated-work.md). It shows at most the first 500 loaded events in that source. Gaps and omissions can change the interpretation. Reopen replay to include new observations.
- Matching uses the native request and paired result in the revealed prefix. If a later record reuses a call ID, stepping forward can withdraw an earlier link. **Following reply** uses the recorded correlation. **Next in source** is a sequence link, with no claim about causality. Multiple calls can lead to a single reply.
- Wait, interrupt and close requests record intent. They do not establish a blocking interval or cancellation. An inbound message is separate from a completed tool return. Recognized Claude launch and completion markers require content capture. Forked and inherited work stays separate from a new launch.
- Current family metadata supplies navigation only. Child links are withheld on ambiguity, cycles, an incomplete parent chain, or a family larger than 100 sources. Session clocks never order different agents. Closing this panel discards its history read.

## Follow a task across agents

With content enabled, open **Multi-agent timeline** from a parent’s coordination replay. This explicitly loads linked histories. **Single transcript** returns to the original replay. Cancel a pending read or close the panel to discard it. The default metadata view never requests those extra files.

1. Each lane is one agent. Follow a launch to **Child start**, then a **Completed return** back to the parent when available. Compare **Next in source** with the child’s answer. A launch receipt identifies a child, and a verified return establishes a handoff. Neither establishes how the answer influenced the next decision.
2. Open **Check evidence** to see who ran a command. Select an attempt to inspect the result, then **Request** for the arguments. Look for a pass before a later edit. A narrower rerun or another agent’s pass cannot refresh that attempt. **Verification → Workspace revisions** provides more detail on recorded Git observations.
3. Choose **Start timeline** and step through the records. Rewinding hides later results, edits and links. The layout is built from a fixed set of histories, so its order and total length can reflect information established later. Replaying a different set of sources can change those relationships.
4. **Show dependency path** highlights one longest chain of revealed records leading to the selection, counted in events. Columns reflect dependency depth. Independent events in the same column have no established relative order. Horizontal distances do not measure time or prove parallel execution.
5. Expand **recorded waits** for request-to-response intervals on a single source clock. Missing, conflicting or reversed timestamps leave a duration unknown. Intervals can overlap. Their sum cannot establish blocked time or the critical path in seconds.

### Evidence limits

A timeline starts with a complete selected history. It loads direct children in launch order, then nested children where uniquely linked. A Codex return needs an exact final answer and matching endpoints. A completed Claude Code receipt must match the child’s unique terminal answer. Asynchronous receipts, reused tasks, forks and ambiguous identities can leave gaps. A missing return does not prove the child failed or was ignored.

The timeline accepts up to eight lanes, 2,000 events and 24 MiB of serialized event arrays, with at most twelve child read attempts. Each source also has the individual history limits. Oversized or incomplete sources stay out of the joint graph. Look for **Evidence gaps** at the end of replay. If the observed family changes, reopen replay to read fresh evidence.
