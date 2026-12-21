import {recordedChecks} from './check-evidence.mjs';
import {failureRecovery, failureWindow} from './failure-recovery.mjs';
import {maxTreeEvents, maxTreeLanes} from './failure-tree-sources.mjs';
import {timelineBranch} from './timeline-order.mjs';
import {completionFinding, namedClaimRunner} from './verification-claims.mjs';

const enabled = {includeContent:true};
const maxFindings = 128;
const failure = e => ['tool.result','api.error','hook.summary'].includes(e.kind) &&
  (e.error || e.outcome?.status === 'failure');

function standalone(events, index) {
  const offset = events[index].source.offset;
  return events[index-1]?.source.offset !== offset && events[index+1]?.source.offset !== offset;
}

// The collector checks inventory membership. Revalidate its frozen links once
// per edge. Parents must precede their children in this read.
function evidenceTree(lanes) {
  const sessions = [], scopes = [], ids = new Set(), paths = new Set();
  let total = 0;
  for (const lane of lanes) {
    const history = lane?.history;
    const session = history?.session;
    if (!session?.id || !session.reader_id || !Number.isSafeInteger(session.generation) || session.generation < 1 ||
        session.context?.forked_from_id ||
        ids.has(session.id) || paths.has(session.path) || history.limited || history.diagnostics ||
        history.omitted || history.owner_conflict || !Array.isArray(history.events) ||
        (total += history.events.length) > maxTreeEvents) return;
    const report = recordedChecks(history,enabled);
    if (report.gaps.length) return;
    ids.add(session.id);
    paths.add(session.path);
    sessions.push(session);
    scopes.push({history,events:history.events.slice(),report});
  }

  for (let child = 1; child < lanes.length; child++) {
    const {parent} = lanes[child];
    if (!Number.isInteger(parent) || parent < 0 || parent >= child) return;
    const edge = timelineBranch(lanes,sessions,child);
    if (!edge) return;
    // A matching fragment of a split Codex row cannot stand for a whole
    // answer. Keep the launch receipt and leave the return unverified.
    if (edge.answer != null && edge.completion !== edge.receipt &&
        (!standalone(scopes[child].events,edge.answer) || !standalone(scopes[parent].events,edge.completion))) {
      edge.answer = edge.completion = null;
    }
    const {launch:request,receipt:result,completion,answer} = edge;
    scopes[child].edge = {parent,child,request,result,completion,answer};
    if (answer != null && completion !== result) {
      // Only exact structured final returns may be transparent to the
      // parent's claim boundary. Keep positions, offsets and turn IDs.
      // The original transcript still supplies all recovery evidence.
      const {events} = scopes[parent];
      if (events[completion].kind !== 'agent.message') return;
      events[completion] = {...events[completion],kind:'delegation.return'};
    }
  }
  for (const {edge} of scopes.slice(1)) {
    const {events,report} = scopes[edge.parent];
    const {begin,end} = failureWindow(events,edge.request);
    const last = edge.completion ?? edge.result;
    edge.sameTask = last < end && events[end]?.source.offset !== events[last].source.offset &&
      events[begin-1]?.source.offset !== events[edge.request].source.offset;
    if (!edge.sameTask || (end < events.length && !['message.user','turn.ended'].includes(events[end].kind)) ||
        events[end]?.source.offset === events[end-1].source.offset) continue;
    const claim = completionFinding({events:events.slice(0,end)},report,enabled);
    if (!claim) continue;
    const prompt = claim.links[0].index, statement = claim.links.at(-1).index;
    const native = sessions[edge.parent].agent === 'codex' ? 'response_item:message' : 'assistant';
    if (!events[statement].error && events[statement].captured === true && events[statement].native_type === native &&
        events[prompt].source.offset < events[edge.request].source.offset &&
        events[statement].source.offset > events[last].source.offset) edge.claim = statement;
  }
  return scopes;
}

function describe(edge, ordered) {
  if (edge.completion == null) return {
    title:'Launch receipt only',
    detail:'A child was identified. Without a matching return, the order of this failure and any parent reply is unknown.',
  };
  if (edge.answer == null) return {
    title:'Return unmatched',
    detail:'The parent recorded a completed return. Its content could not be matched to a unique final child answer.',
  };
  if (!ordered) return {
    title:'Return path incomplete',
    detail:'A final answer matches here, but a missing link or task boundary prevents ordering the original failure against this reply.',
  };
  return edge.claim != null ? {
    title:'Claim after return',
    detail:'The final answer arrived before this statement. Delivery alone cannot show what the parent used.',
  } : {
    title:'Matched return',
    detail:'The final answer matches the parent’s return record. No standalone completion claim was identified in this launch task.',
  };
}

function finding(scopes, lane, recovery) {
  const {index} = recovery;
  const origin = scopes[lane];
  const check = origin.report.checks.find(c => c.result === index && c.outcome?.status === 'failure');
  // The source-local retry scan stops at agent communication, even when
  // that message is a matched return in the tree. Do not infer an unresolved
  // failure from the absence of retries beyond that comparison boundary.
  const {end:retryEnd} = failureWindow(origin.history.events,index);
  if (origin.events[retryEnd]?.kind === 'delegation.return' && recovery.status !== 'not_applicable')
    recovery = {...recovery,status:'uncertain',title:'Retry window ended at a child return',
      detail:'The recorded return interrupts local retry matching. Inspect later calls in this agent’s history.'};
  const {status} = recovery;
  const hops = [];
  let ordered = true, at = index;
  for (let scope = scopes[lane]; scope.edge; scope = scopes[scope.edge.parent]) {
    const {edge,events} = scope;
    const {answer,parent,completion,claim} = edge;
    if (ordered) {
      const {end} = failureWindow(events,at);
      ordered = edge.sameTask && answer != null && answer < end &&
        events[at].source.offset < events[answer].source.offset &&
        events[answer].source.offset !== events[end]?.source.offset;
    }
    let conflict = false;
    if (ordered && claim != null && check && ['failed_again','no_retry'].includes(status)) {
      const named = namedClaimRunner(scopes[parent].events[claim].content);
      if (!named || named.toLowerCase() === check.runner.toLowerCase()) conflict = true;
    }
    hops.push({...edge,ordered,conflict,...describe(edge,ordered)});
    at = completion;
  }

  const result = {lane,index,recovery,hops};
  if (hops.some(h => h.conflict)) return {...result,tone:'danger',title:'Possible claim conflict',
    detail:'A completion statement follows a verified return path from a failed ' + check.runner +
      ' check. Inspect its scope and the answers delivered. Another agent’s pass cannot establish recovery here.'};
  if (status === 'succeeded') return {...result,tone:'success',title:'Matching retry succeeded',
    detail:'The last matching call succeeded in this agent’s task. Overall completion remains unverified.'};
  if (hops.some(h => h.claim != null && !h.ordered)) return {...result,tone:'warning',title:'Claim order unverified',
    detail:'A parent reported completion, but the records do not establish whether this failure preceded the statement.'};
  if (hops.some(h => h.claim != null)) return {...result,tone:'warning',title:'Claim scope unverified',
    detail:'Compare the completion statement with this failure. The check, retry evidence or named runner does not establish a conflict.'};
  return {...result,tone:'warning',title:recovery.title,detail:hops.length
    ? 'Follow the handoffs to inspect which answers reached the parent. This path contains no verified completion statement.'
    : 'This failure belongs to the main agent. Use its own history to review the outcome.'};
}

export function analyzeFailureTree(tree, {includeContent = false, ref} = {}) {
  if (includeContent !== true) return {findings:[],gaps:['Cross-agent analysis needs --include-content.']};
  const {lanes,selected} = tree || {};
  const gaps = [...(tree?.gaps || [])], findings = [];
  const blocked = note => ({findings:[],gaps:[...gaps,note]});
  if (lanes?.length === 0 && gaps.length) return {findings,gaps};
  if (!Array.isArray(lanes) || !lanes.length || lanes.length > maxTreeLanes || lanes[0]?.parent != null || lanes[0]?.link != null)
    return blocked('Invalid delegation tree. Reload the investigation.');
  const scopes = evidenceTree(lanes);
  if (!scopes) return blocked('A source or delegation changed. Reload the investigation.');

  // Recovery scans one full history for late duplicates and the last exact
  // retry. Bound those scans, reserve the selected occurrence and take one
  // recent failure per lane per round so a noisy root cannot hide a leaf.
  let anchor = -1;
  if (ref != null) {
    const history = lanes[selected]?.history;
    const recovery = history && failureRecovery(history,ref,enabled);
    if (!recovery || recovery.index < 0)
      return blocked('This failure no longer matches the selected source. Refresh history and select it again.');
    anchor = recovery.index;
    findings.push(finding(scopes,selected,recovery));
  }
  const queues = lanes.map(({history},lane) => {
    const queue = [];
    history.events.forEach((e,i) => {
      if (failure(e) && !(lane === selected && i === anchor)) queue.push(i);
    });
    return queue;
  });
  let unmatched = 0, count = findings.length;
  while (count < maxFindings && queues.some(q => q.length)) {
    for (const [lane,queue] of queues.entries()) {
      if (!queue.length) continue;
      const index = queue.pop(), {history} = lanes[lane];
      const recovery = failureRecovery(history,history.events[index].failure_ref,enabled);
      if (recovery.index === index) findings.push(finding(scopes,lane,recovery));
      else unmatched++;
      if (++count === maxFindings) break;
    }
  }
  if (unmatched) gaps.push(unmatched + (unmatched === 1 ? ' failure record' : ' failure records') + ' lacked a unique reference.');
  const omitted = queues.reduce((n,q) => n + q.length,0);
  if (omitted) gaps.push(omitted + (omitted === 1 ? ' earlier failure' : ' earlier failures') +
    ' omitted. Open a specific failure to include it in this read.');
  return {findings,gaps};
}
