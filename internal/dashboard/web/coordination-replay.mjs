import {linkedChildren} from './helpers.mjs';
import {requestEvidence} from './repeated-work.mjs';

export const maxSteps = 500;
const launch = new Set(['spawn_agent','Agent','Task']);
const operations = new Map([
  ['send_message','Message request'],['send_input','Input request'],['SendMessage','Message request'],
  ['followup_task','Follow-up request'],['wait_agent','Wait request'],['wait','Wait request'],
  ['interrupt_agent','Interrupt request'],['close_agent','Close request'],
]);

// A family path is a display aid. A launch link must have an unambiguous
// native parent chain, independent of inventory ordering and display times.
function lineage(child, sessions) {
  const seen = new Set();
  let node = child;
  while (node) {
    if (seen.has(node.id)) return false;
    seen.add(node.id);
    const parent = node.context?.parent_thread_id;
    if (!parent) return true;
    const matches = sessions.filter(s => s.agent === node.agent && s.session_id === parent &&
      (node.agent !== 'claude' || s.context?.parent_thread_id !== parent));
    if (matches.length !== 1) return false;
    node = matches[0];
  }
  return false;
}

function recipient(parent, result, sessions) {
  if (sessions.length > 100) return null;
  const [child] = linkedChildren(sessions, parent, result);
  if (!child || child.status !== 'watching' || child.context?.forked_from_id ||
      !lineage(child, sessions)) return null;
  return child;
}

export function replayHeading(e) {
  if (e.inherited) return 'Inherited record';
  if (e.return_state === 'completed') return 'Recorded agent return';
  if (e.kind === 'tool.requested') {
    const op = e.coordination?.operation;
    if (launch.has(op)) return 'Launch request';
    return operations.get(op) || 'Tool request';
  }
  if (e.kind === 'tool.result') return e.error || e.outcome?.status === 'failure' ? 'Failed result' : 'Tool result';
  if (e.kind === 'agent.message') return 'Recorded agent message';
  if (e.kind === 'agent.communication') return 'Communication metadata';
  return ({'message.assistant':'Assistant reply','message.user':'User record',
    'context.compacted':'Context compacted','turn.started':'Turn started','turn.ended':'Turn ended'})[e.kind] || e.kind;
}

// The prefix is the evidence set. Later results, duplicate IDs and replies
// cannot change a prior replay step. The current session inventory is used
// only to offer navigation, never to populate a future result.
export function replayPrefix(parent, sessions, events, cursor) {
  const limit = Math.min(events.length,maxSteps);
  if (!Number.isInteger(cursor) || cursor < 0 || cursor > limit) throw Error('Invalid replay position.');
  return {...replayRows(parent,sessions,events.slice(0,cursor)),limit,omitted:events.length-limit};
}

// Single-source and multi-agent replay share this pairing policy. Callers
// supply only the revealed part of one bounded, frozen history.
export function replayRows(parent, sessions, prefix) {
  const pairs = requestEvidence(prefix);
  const rows = prefix.map((event,index) => ({index,title:replayHeading(event),event,links:[],note:''}));
  const join = (from,to,left,right) => {
    rows[from].links.push({label:left,index:to});
    rows[to].links.push({label:right,index:from});
  };
  // Index the next eligible action once so selection remains linear even
  // in a long tool-heavy lane.
  const following = [];
  let nextAction;
  for (let i = rows.length-1; i >= 0; i--) {
    following[i] = nextAction;
    const e = rows[i].event;
    if (!e.inherited && (['tool.requested','message.assistant','message.user'].includes(e.kind) ||
        e.kind.startsWith('turn.'))) nextAction = rows[i];
  }
  let attempts = 0, matched = 0;
  for (const row of rows) {
    const {event:e,index} = row;
    if (e.inherited) { row.note = 'History carried over from another source. No new execution inferred.'; continue; }
    if (e.kind === 'agent.message' || e.kind === 'agent.communication') {
      row.note = 'A recorded message alone cannot establish delivery, completion or use.';
    }
    if (e.kind !== 'tool.requested') continue;
    row.attempt = ++attempts;
    const pair = pairs(index);
    const result = rows[pair.result];
    if (!result || result.event.inherited || e.partial_record) {
      row.note = !result ? pair.gap : 'Partial or inherited evidence. No new result linked.';
      continue;
    }
    matched++;
    join(index,pair.result,'Result','Request');
    const op = e.coordination?.operation;
    if (launch.has(op) && !result.event.error && pair.outcome !== 'failure') {
      result.child = recipient(parent,result.event,sessions);
      if (result.event.return_state !== 'completed') {
        result.title = result.event.return_state === 'async_launched' || result.child ?
          'Launch receipt' : 'Launch response';
        result.note = 'This response does not establish a completed return.';
      }
      if (!result.child) result.note += ' No unique child with a verified parent chain.';
    }
    if (pair.reply !== null && !rows[pair.reply].event.inherited) {
      join(pair.result,pair.reply,'Following reply','Earlier result');
    }
    const next = following[pair.result];
    if (next && next.index !== pair.reply &&
        ['tool.requested','message.assistant'].includes(next.event.kind) &&
        !(e.turn_id && next.event.turn_id && e.turn_id !== next.event.turn_id)) {
      join(pair.result,next.index,'Next in source','Earlier in source');
    }
  }
  for (const row of rows) {
    if (row.event.kind === 'tool.result' && !row.event.inherited && !row.links.some(l => l.label === 'Request')) {
      row.note = 'No unique request in the revealed records.';
    }
  }
  return {rows,attempts,matched};
}
