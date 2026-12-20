import {replayRows} from './coordination-replay.mjs';

// Links are local to the selected source unless a specific graph edge
// supplies both lane and index. A repeated call ID in another lane is inert.
export function timelineDetails(frame,lanes,step) {
  if (!frame.visible(step)) return;
  const {lane,index} = step;
  const {session,events} = lanes[lane].history;
  const visible = events.slice(0,frame.lengths[lane]);
  const {rows} = replayRows(session,lanes.map(l => l.history.session),visible);
  const {title,attempt,event,note,links} = rows[index];
  const cross = frame.links(step);
  const handback = cross.some(link => link.label === 'Child answer');
  const local = links.map(link => ({...link,lane}));
  // Codex returns are separate messages, not results of a launch call.
  // Stop at the next user or turn boundary. Sequence never establishes use.
  if (handback && event.kind === 'agent.message') {
    const next = rows.slice(index+1).find(({event:e}) =>
      ['tool.requested','message.assistant','message.user'].includes(e.kind) || e.kind.startsWith('turn.'));
    if (next && ['tool.requested','message.assistant'].includes(next.event.kind) &&
        !(event.turn_id && next.event.turn_id && event.turn_id !== next.event.turn_id)) {
      local.push({label:'Next in source',lane,index:next.index});
    }
  }
  return {
    title:handback ? 'Matched child return' : title,
    note:handback ? 'The parent recorded this answer. A later action alone cannot establish that it used the answer.' : note,
    attempt,links:[...cross,...local],
  };
}
