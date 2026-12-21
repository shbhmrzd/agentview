import {recordedChecks} from './check-evidence.mjs';
import {delegationLinks} from './delegated-verification.mjs';
import {failureRecovery, failureWindow} from './failure-recovery.mjs';
import {requestEvidence} from './repeated-work.mjs';
import {completionFinding} from './verification-claims.mjs';

// The adapter keeps the final component of coordination operation names.
// Only recognize the provider's native tool names here.
function handoff(agent, e) {
  if (e.kind !== 'tool.requested') return;
  const op = e.coordination?.operation;
  if (agent === 'claude') {
    if (e.native_type === 'assistant' && ['Agent','Task'].includes(op) && e.tool === op) return 'launch';
  } else if (e.native_type === 'response_item:function_call' && ['spawn_agent','followup_task'].includes(op) &&
      [op,'functions.'+op,'collaboration.'+op].includes(e.tool)) {
    return op === 'spawn_agent' ? 'launch' : 'followup';
  }
}

function response(index, event, link) {
  if (event.error || event.outcome?.status === 'failure')
    return {index, kind:'receipt', title:'Delegation request reported an error',
      detail:'Check the recorded result before assuming another agent started work.'};
  if (!link)
    return {index, kind:'receipt', title:'Delegation response',
      detail:'A paired result was recorded. Child identity and completion are unverified.'};
  const childID = link.child.id;
  if (link.parent.agent === 'claude' && link.returnState === 'completed')
    return {index, kind:'return', childID, title:'Child return recorded',
      detail:'The parent recorded a completed return. Its use and the outcome of the original failure are unknown.'};
  return {index, kind:'receipt', childID, title:'Child launch receipt',
    detail:'The response identifies a child. Inspect its history for the actual work and outcome.'};
}

// A passing check can have the same command but different working directory,
// input group or intervening ambiguous attempts. Use the same evidence as the
// retry summary and require its final attempt to be this particular check.
function matchesRecovery(history, index, last) {
  const recovery = failureRecovery(history, history.events[index].failure_ref, {includeContent:true});
  const attempt = recovery.attempts.at(-1);
  return recovery.index === index && recovery.status === 'succeeded' &&
    attempt.request === last.request && attempt.result === last.result;
}

// Reuse the existing standalone-claim policy. Pair calls over the full read
// so late duplicates still invalidate earlier links. End at a clear task
// boundary so newer tasks neither hide a prior claim nor supply its evidence.
function claimAfter(history, index, end, evidence) {
  const {events} = history;
  if (end < events.length && !['turn.ended','message.user'].includes(events[end].kind)) return;
  const report = recordedChecks(history, {includeContent:true, evidence});
  const finding = completionFinding({events:events.slice(0,end)}, report, {includeContent:true});
  if (!finding) return;
  const prompt = finding.links[0].index, claim = finding.links.at(-1).index;
  const at = events[index].source.offset;
  if (at <= events[prompt].source.offset || at >= events[claim].source.offset) return;
  let {title, detail} = finding;
  const last = report.checks.findLast(c => c.request > prompt && c.request < claim);
  if (finding.status === 'passed' && last.start <= at) {
    title = 'Claim without a subsequent check';
    detail = 'The passing check started before this failure. No later supported test request was identified.';
  } else if (finding.status === 'passed' && !matchesRecovery(history, index, last)) {
    title = 'Claim with separate check evidence';
    detail = 'A check passed, but it cannot establish recovery from the selected failure.';
  } else if (finding.status === 'uncertain' && !last) {
    detail += ' No supported test request was identified in this task.';
  }
  return {kind:'claim', index:claim, title, detail};
}

// All output positions belong to history.events. Only a verified child source
// ID may leave this analysis. Keep tool input, result and message content out.
export function failureFollowup(history, index, {includeContent = false, source = history.session, sessions = []} = {}) {
  const {events} = history, failed = events[index];
  if (!Number.isInteger(index) || !['tool.result','api.error','hook.summary'].includes(failed?.kind) ||
      !(failed.error || failed.outcome?.status === 'failure') ||
      !['codex','claude'].includes(source?.agent) || source.capture_mode !== 'file_observation' ||
      source.status !== 'watching' || !source.session_id?.trim() ||
      history.partial || history.owner_conflict || history.limited || history.diagnostics || history.omitted ||
      events.some(e => e.partial_record || e.inherited || e.checkpoint_replay)) {
    return {items:[], note:'Follow-up requires a recorded failure in a complete, readable source.'};
  }

  // Keep retry and follow-up boundaries identical. A Claude block sharing a
  // record with a user prompt has no independent order against that prompt.
  const {begin, end} = failureWindow(events, index);
  if (events[begin-1]?.source.offset === failed.source.offset || events[end]?.source.offset === failed.source.offset)
    return {items:[], note:'The failure shares a source record with a task boundary.'};
  const items = [];
  const evidence = requestEvidence(events);
  const parent = {...history, session:source};
  const claim = includeContent === true && events[end]?.source.offset !== events[end-1].source.offset &&
    claimAfter(parent, index, end, evidence);
  if (claim) items.push(claim);

  const request = events.findIndex(e => e.kind === 'tool.requested' && e.id === failed.request?.id);
  if (request >= begin && failed.kind === 'tool.result') {
    const {result, reply} = evidence(request);
    if (result === index && reply != null && reply < end && reply !== claim?.index &&
        events[reply].source.offset > failed.source.offset && events[reply].source.offset !== events[end]?.source.offset) {
      items.push({kind:'reply', index:reply, title:'Following assistant reply',
        detail:'This reply follows the failed call. It may address several results.'});
    }
  }

  let links;
  for (let i = index + 1; i < end; i++) {
    const event = events[i];
    const kind = handoff(source.agent, event);
    if (!kind || event.source.offset <= failed.source.offset || event.source.offset === events[end]?.source.offset) continue;
    const {result} = evidence(i);
    const paired = result != null && result < end && events[result].tool === event.tool &&
      events[result].source.offset > event.source.offset && events[result].source.offset !== events[end]?.source.offset;
    items.push({index:i, kind:'delegation', title:kind === 'launch' ? 'Child launch requested' : 'Agent follow-up requested',
      detail:paired ? 'A later delegation in the same source. Its purpose may differ from this failure.'
        : 'No unique response was established before the task boundary.'});
    if (!paired) continue;
    if (includeContent === true && kind === 'launch') {
      links ??= delegationLinks(parent, sessions, {includeContent:true}).links;
    }
    items.push(response(result, events[result], links?.find(link => link.request === i && link.result === result)));
  }
  items.sort((a,b) => a.index - b.index);
  const notes = [];
  if (includeContent !== true) notes.push('Completion claims and child attribution require --include-content.');
  if (!items.length) notes.push('No further handoff or reply linked in this task.');
  return {items, note:notes.join(' ')};
}
