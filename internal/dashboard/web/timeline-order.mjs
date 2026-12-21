import {recordedChecks} from './check-evidence.mjs';
import {linkedChildren} from './helpers.mjs';
import {revisionOrder} from './revision-order.mjs';
import {maxTimelineLanes, maxTimelineEvents} from './timeline-sources.mjs';

const unavailable = detail => ({steps:[], gaps:[detail]});
const ref = ({lane,index}) => ({lane,index});
const identifier = value => typeof value === 'string' && value.trim() !== '';

function complete({session,events,owner_conflict,partial,limited,omitted,diagnostics}) {
  return !owner_conflict && !partial && !limited && !omitted && !diagnostics &&
    Array.isArray(events) && events.length > 0 && session?.status === 'watching' &&
    !session.context?.forked_from_id && session.capture_mode === 'file_observation' &&
    [session.id,session.session_id,session.path,session.reader_id].every(identifier) &&
    Number.isSafeInteger(session.generation) && session.generation > 0;
}

// A completed Claude tool return establishes a result in the parent.
// Joining the child needs the exact report validated by the adapter. The
// displayed result may contain a native hand-back frame or footer.
function claudeAnswer(events, index, receipt) {
  const digest = receipt.return_hash, answer = events[index];
  return typeof digest === 'string' && /^[0-9a-f]{64}$/.test(digest) &&
    answer?.native_type === 'assistant' && answer.kind === 'message.assistant' &&
    answer.captured === true && !answer.clipped && !answer.error && identifier(answer.content) &&
    answer.answer_hash === digest && (index === 0 || events[index-1].source.offset < answer.source.offset) &&
    !events.some((e,i) => i !== index && e.kind === 'message.assistant' && e.answer_hash === digest);
}

// The collector checked the full inventory. Check the frozen launch again
// against these particular lanes before using any event indices from it.
export function timelineBranch(lanes, sessions, lane) {
  const {history,parent,link} = lanes[lane];
  if (!Number.isInteger(parent) || !lanes[parent] || parent === lane || !link?.refs ||
      !Array.isArray(link.refs.related_agent_ids) || !Array.isArray(link.refs.related_agent_paths) ||
      !Number.isInteger(link.request) || !Number.isInteger(link.result) ||
      link.request < 0 || link.request >= link.result || link.result >= lanes[parent].history.events.length ||
      linkedChildren(sessions,sessions[parent],link.refs)[0] !== history.session) return;
  const owner = lanes[parent].history;
  const {launch,completion,gaps} = revisionOrder(link,owner,history,{includeContent:true});
  if (gaps.length) return;
  const {session,events} = history;
  const id = session.agent === 'claude' ? session.context?.agent_id : session.session_id;
  const path = session.context?.agent_path;
  // Recheck ownership if a second launch in this read now names the child.
  if (owner.events.some((e,i) => i !== link.result && e.kind === 'tool.result' &&
      /^(?:(?:collaboration|functions)\.)?spawn_agent$|^(?:Agent|Task)$/.test(e.tool) &&
      (e.related_agent_ids?.includes(id) || (path && e.related_agent_paths?.includes(path))))) return;
  // An optional trailing turn marker need not precede delivery.
  const last = events.length - (events.at(-1).kind === 'turn.ended' ? 2 : 1);
  const matched = completion != null &&
    (session.agent === 'codex' || claudeAnswer(events,last,owner.events[completion]));
  return {lane,launch,receipt:link.result,completion,answer:matched ? last : null};
}

function connect(left, right, forward, back, requires) {
  const gate = requires ? {requires:ref(requires)} : {};
  left.links.push({...ref(right),label:forward,...gate});
  right.links.push({...ref(left),label:back,...gate});
}

// The two kinds of edge are source sequence and proven delegation. A
// receipt can identify the child without preceding its first recorded work.
// Navigation links are separate and require all cited records to be visible.
function attach(parent, child, {launch,receipt,completion,answer}) {
  child[0].predecessors.push(ref(parent[launch]));
  connect(parent[launch],child[0],'Child start','Launch request',parent[receipt]);
  if (receipt !== completion) connect(parent[receipt],child[0],'Child start','Launch receipt');
  if (answer == null) return;
  parent[completion].predecessors.push(ref(child[answer]));
  connect(child[answer],parent[completion],'Completed return','Child answer');
}

export function timelineOrder(snapshot, {includeContent = false} = {}) {
  if (includeContent !== true) return unavailable('Multi-agent ordering needs --include-content.');
  const {lanes, gaps = []} = snapshot || {};
  if (Array.isArray(lanes) && !lanes.length && gaps.length) return {steps:[],gaps:[...gaps]};
  if (!Array.isArray(lanes) || !lanes.length || lanes.length > maxTimelineLanes ||
      lanes[0]?.parent != null || lanes[0]?.link != null) return unavailable('Missing root or invalid lane count.');
  let count = 0;
  const sessions = [], ids = new Set(), paths = new Set(), owners = new Set();
  for (const lane of lanes) {
    if (!lane?.history || !complete(lane.history)) return unavailable('Each lane needs a complete source history.');
    const {session,events} = lane.history;
    count += events.length;
    if (count > maxTimelineEvents) return unavailable('The timeline exceeds its event limit.');
    // A Claude subagent can share its parent's session ID.
    const owner = session.agent === 'claude' ? session.context?.agent_id || session.session_id : session.session_id;
    if (!identifier(owner) || ids.has(session.id) || paths.has(session.path) || owners.has(owner) ||
        events.some(e => !identifier(e?.id) || !identifier(e.kind))) return unavailable('Missing or ambiguous source identity.');
    sessions.push(session);
    ids.add(session.id);
    paths.add(session.path);
    owners.add(owner);
  }
  if (owners.has(sessions[0].context?.parent_thread_id)) return unavailable('The root has a conflicting ancestor.');
  if (lanes.length === 1 && recordedChecks(lanes[0].history,{includeContent}).gaps.length)
    return unavailable('The source is unordered or incomplete.');

  const children = lanes.map(() => new Map());
  for (let i = 1; i < lanes.length; i++) {
    const edge = timelineBranch(lanes,sessions,i);
    if (!edge || children[lanes[i].parent].has(edge.launch))
      return unavailable('A launch, receipt or child identity changed. Reload the timeline.');
    children[lanes[i].parent].set(edge.launch,edge);
  }

  const notes = [...gaps];
  const rows = lanes.map(({history},lane) => history.events.map((_,index) =>
    ({lane,index,level:0,links:[],predecessors:index ? [{lane,index:index-1}] : []})));
  // Each child has one parent. Visiting its whole branch at launch makes
  // the level of its answer known before the parent reaches a return.
  // A level is dependency depth, never a duration or proof of concurrency.
  const rank = new Map();
  function visit(lane) {
    rank.set(lane,rank.size);
    for (const step of rows[lane]) {
      for (const p of step.predecessors) step.level = Math.max(step.level,rows[p.lane][p.index].level+1);
      const edge = children[lane].get(step.index);
      if (!edge) continue;
      attach(rows[lane],rows[edge.lane],edge);
      if (edge.completion == null)
        notes.push('Lane ' + (edge.lane+1) + ' has no verified return. A launch receipt alone cannot establish completion.');
      else if (edge.answer == null)
        notes.push('Lane ' + (edge.lane+1) + ' has a parent return without a unique matching final child answer.');
      visit(edge.lane);
    }
  }
  visit(0);
  if (rank.size !== lanes.length) return unavailable('Disconnected or cyclic lane ancestry.');
  const steps = rows.flat().sort((a,b) => a.level-b.level || rank.get(a.lane)-rank.get(b.lane));
  return {steps,gaps:notes};
}
