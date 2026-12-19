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
