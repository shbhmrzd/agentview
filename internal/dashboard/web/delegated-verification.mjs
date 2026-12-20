import {linkedChildren} from './helpers.mjs';
import {literalObject, recordedChecks} from './check-evidence.mjs';
import {requestEvidence} from './repeated-work.mjs';
import {checkState, verificationReport} from './verification.mjs';

const identity = s => s && JSON.stringify([s.agent, s.id, s.session_id, s.path, s.reader_id, s.generation,
  s.capture_mode, s.status, s.parent_evidence, s.context?.parent_thread_id, s.context?.forked_from_id,
  s.context?.agent_id, s.context?.agent_path]);
const readable = s => s?.capture_mode === 'file_observation' && s.status === 'watching' &&
  s.id && s.path && s.reader_id && Number.isSafeInteger(s.generation) && s.generation > 0 &&
  s.session_id?.trim() && !s.context?.forked_from_id;

// Resolve against the *full* dashboard inventory, including unavailable copies.
// Claude's layout identifies a family. Its children may share the root ID.
function family(parent, sessions) {
  const claude = parent.agent === 'claude';
  const sources = new Map(), direct = [];
  for (const s of sessions) {
    if (s.agent !== parent.agent) continue;
    if (s.id === parent.id || s.context?.parent_thread_id === parent.session_id) direct.push(s);
    if (claude && s.context?.parent_thread_id === s.session_id) continue;
    sources.set(s.session_id, sources.has(s.session_id) ? null : s);
  }
  if (!readable(parent) || identity(sources.get(parent.session_id)) !== identity(parent) ||
      (claude && (parent.context?.parent_thread_id || parent.context?.agent_id))) return;

  // Reject cycles, missing ancestors and duplicate native IDs anywhere in
  // the recorded chain. A shared project, task name or group is insufficient.
  const seen = new Set();
  for (let s = parent; s.context?.parent_thread_id; s = sources.get(s.context.parent_thread_id)) {
    if (seen.has(s.id) || !sources.get(s.context.parent_thread_id)) return;
    seen.add(s.id);
  }

  return refs => {
    const [child] = linkedChildren(direct, parent, refs);
    if (!readable(child) || child.path === parent.path) return;
    if (claude) {
      if (child.parent_evidence !== 'Claude transcript directory layout' ||
          !child.context.agent_id?.trim() || !parent.path.endsWith('.jsonl') ||
          !child.path.startsWith(parent.path.slice(0,-6) + '/subagents/')) return;
    } else if (child.parent_evidence !== 'native parent_thread_id' || sources.get(child.session_id) !== child ||
        (refs.related_agent_ids.length && refs.related_agent_ids[0] !== child.session_id)) return;
    return child;
  };
}

const receiptKeys = new Set(['agent_id','agentId','task_name','nickname','status','success']);

function receipt(agent, request, result) {
  if (!result || request.correlation_status !== 'pending' || !request.captured || request.clipped ||
      !result.captured || result.clipped || result.error || result.outcome?.status === 'failure' ||
      result.tool !== request.tool || result.source.offset <= request.source.offset) return;
  const {related_agent_ids:ids = [], related_agent_paths:paths = []} = result;
  if (ids.length > 1 || paths.length > 1 || !(ids.length || paths.length)) return;
  if (agent === 'claude') {
    // A row-level agentId is ambiguous when several results share the row.
    // Only a single, recognized return gets a state from the adapter.
    if (!['Agent','Task'].includes(request.tool) || request.tool !== request.coordination.operation ||
        request.native_type !== 'assistant' || result.native_type !== 'user' || paths.length ||
        !['completed','async_launched'].includes(result.return_state)) return;
  } else {
    if (!['spawn_agent','collaboration.spawn_agent','functions.spawn_agent'].includes(request.tool) ||
        request.coordination.operation !== 'spawn_agent' || request.native_type !== 'response_item:function_call' ||
        result.native_type !== 'response_item:function_call_output') return;
    const raw = literalObject(result.content);
    // A native ID alone does not override an unsuccessful launch. Keep
    // unknown receipt shapes out of this attribution path.
    if (!raw || Object.keys(raw).some(key => !receiptKeys.has(key)) ||
        ('success' in raw && raw.success !== true) ||
        ('status' in raw && !['success','launched','running','completed'].includes(raw.status)) ||
        ('agent_id' in raw && 'agentId' in raw) ||
        ('agent_id' in raw ? raw.agent_id : raw.agentId) !== ids[0] || raw.task_name !== paths[0]) return;
  }
  return {related_agent_ids:[...ids], related_agent_paths:[...paths]};
}

const launchTool = /^(?:(?:collaboration|functions)\.)?spawn_agent$|^(?:Agent|Task)$/;
const reassignment = /^(?:(?:collaboration|functions)\.)?(?:followup_task|resume_agent)$/;

// A later task can reuse an entire child transcript. With no per-task
// boundary, an explicit target can exclude a link, never establish one.
// resume_agent can be present without a normalized coordination record.
function reassignedTargets(events) {
  const targets = new Set();
  for (const e of events) {
    if (e.kind !== 'tool.requested' ||
        !(reassignment.test(e.tool) || reassignment.test(e.coordination?.operation))) continue;
    const raw = e.captured && !e.clipped && literalObject(e.content);
    if (e.captured && !e.clipped && !raw) return;
    const refs = [e.coordination?.target, raw?.target, raw?.id, raw?.agent_id, raw?.agentId,
      raw?.task_name, raw?.recipient, raw?.to].filter(ref => typeof ref === 'string' && ref.trim());
    if (!refs.length) return;
    for (const ref of refs) targets.add(ref);
  }
  return targets;
}

// One parent read owns these indices. Record only the comparison scopes,
// never append child results to the parent's claim or recovery evidence.
export function delegationLinks(history, sessions, {includeContent = false} = {}) {
  const none = message => ({links:[], gaps:[message]});
  if (includeContent !== true) return none('Child checks need --include-content.');
  const {session:parent, events} = history;
  const launches = [];
  events.forEach((e,i) => {
    if (e.kind === 'tool.requested' && ['spawn_agent','Agent','Task'].includes(e.coordination?.operation))
      launches.push(i);
  });
  if (!launches.length) return {links:[], gaps:[]};
  if (launches.length > 100) return none('More than 100 launch requests. Inspect child sources individually.');
  const evidence = requestEvidence(events);
  const report = recordedChecks(history, {includeContent, evidence});
  if (history.owner_conflict || history.limited || history.diagnostics || report.gaps.length)
    return none('Child links require a complete, ordered parent read.');
  const resolve = family(parent, sessions);
  if (!resolve) return none('Parent identity or ancestry is missing or ambiguous.');
  const reassigned = reassignedTargets(events);
  if (!reassigned) return none('A follow-up or resume has an unclear target. Inspect the child histories separately.');
  const scopes = new Map();
  for (const {runner, command, directory, request} of report.checks) {
    const scope = {command, directory, request};
    scopes.set('runner:' + runner, scope);
    scopes.set('command:' + command, scope);
    scopes.set(JSON.stringify([command, directory]), scope);
  }
  // Count references even in clipped, failed or otherwise unusable receipts.
  // Neither a repeated launch nor a resume partitions a child's history.
  const calls = new Set(launches.map(i => events[i].call_id));
  const owners = new Map();
  function note(key, index) {
    owners.set(key, owners.has(key) ? null : index);
  }
  events.forEach((e,i) => {
    if (e.kind !== 'tool.result' || (!calls.has(e.call_id) && !launchTool.test(e.tool))) return;
    for (const id of e.related_agent_ids || []) note('id:' + id, i);
    for (const path of e.related_agent_paths || []) note('path:' + path, i);
  });
  const initial = launches.filter(i => {
    const e = events[i];
    const input = e.captured && !e.clipped && literalObject(e.content);
    if (input && 'resume' in input) {
      if (typeof input.resume === 'string') note('id:' + input.resume, null);
      return false;
    }
    return !!input;
  });
  const links = [];
  const lastEdit = report.edits.findLast(edit => edit.outcome?.status === 'success');
  for (const request of initial) {
    const {result} = evidence(request);
    const refs = receipt(parent.agent, events[request], events[result]);
    const child = refs && resolve(refs);
    if (!child) continue;
    const id = parent.agent === 'claude' ? child.context.agent_id : child.session_id;
    const path = child.context.agent_path;
    if (reassigned.has(id) || reassigned.has(path) || reassigned.has(path?.split('/').pop())) continue;
    const keys = ['id:' + id, 'path:' + path];
    if (keys.some(key => owners.has(key) && owners.get(key) !== result)) continue;
    // A receipt can mark launch rather than completion. The edit is only
    // ordered against the receipt in the parent's own transcript.
    const laterEdit = lastEdit?.start > events[result].source.offset ? lastEdit : null;
    links.push({parent, child, request, result, refs, scopes, laterEdit, parentKey:identity(parent), childKey:identity(child),
      launchID:events[request].id, receiptID:events[result].id, returnState:events[result].return_state,
      reader:events[request].source.reader_id, generation:events[request].source.generation, count:events.length});
  }
  return {links, gaps:links.length === launches.length ? [] :
    ['Some launches lack a unique paired receipt and readable direct child, or the child may have received another task.']};
}

export function sameDelegation(link, sessions) {
  return identity(link.parent) === link.parentKey && identity(link.child) === link.childKey &&
    identity(family(link.parent, sessions)?.(link.refs)) === link.childKey;
}

// sameDelegation checks the current inventory. Here the two reads also
// have to belong to those owners and retain the original launch pair.
// The frozen JSONL reader and generation are independent of the live ones.
export function sameDelegationRead(link, parent, child, evidence) {
  const {request, result} = link;
  const launch = parent.events[request], reply = parent.events[result];
  if (identity(link.parent) !== link.parentKey || identity(link.child) !== link.childKey ||
      identity(parent.session) !== link.parentKey || identity(child.session) !== link.childKey ||
      parent.events.length !== link.count || launch?.id !== link.launchID || reply?.id !== link.receiptID ||
      !launch?.coordination || launch.source.reader_id !== link.reader || launch.source.generation !== link.generation ||
      reply.return_state !== link.returnState || evidence(request).result !== result) return false;
  const input = literalObject(launch.content);
  if (!input || 'resume' in input) return false;
  const refs = receipt(parent.session.agent, launch, reply);
  return !!refs && JSON.stringify(refs) === JSON.stringify(link.refs);
}

function compare(scopes, {command, directory, runner}) {
  const other = scopes.get(JSON.stringify([command, directory])) ||
    scopes.get('command:' + command) || scopes.get('runner:' + runner);
  if (!other) return 'No comparable ' + runner + ' evidence in the parent read.';
  const label = 'Parent event ' + (other.request + 1);
  if (other.command === command && other.directory === directory) {
    return label + ' requested the same command' +
      (directory ? ' and directory.' : '. Both requests omit the directory.');
  }
  return label + (other.command === command ? ' has a different directory argument' : ' requested a different command') +
    ' · ' + other.command + ' · ' + (other.directory || 'Directory unspecified') + '.';
}

const titles = {passed:'check passed', failed:'check failed', empty:'no tests observed',
  cached:'cached or up to date', unknown:'check inconclusive', overlap:'order uncertain'};

// Every index below belongs to the child. Tool IDs, timestamps and file
// offsets have no shared order across the two independent reads.
export function delegatedChecks(link, history, {includeContent = false} = {}) {
  const none = message => ({items:[], gaps:[message]});
  if (includeContent !== true) return none('Child checks need --include-content.');
  if (identity(history.session) !== link.childKey || identity(link.parent) !== link.parentKey ||
      history.owner_conflict || history.limited || history.diagnostics)
    return none('Child source changed or the read is incomplete. Reload evidence.');
  const report = verificationReport(history, {includeContent});
  if (report.gaps.length) return {items:[], gaps:report.gaps};
  if (!report.checks.length) return none('No supported test request in the child read. Other checks may have run.');
  const overlap = new Set(report.items.filter(i => i.status === 'overlap').map(i => i.links[0].index));
  const items = report.checks.map(check => {
    const status = overlap.has(check.request) ? 'overlap' : checkState(check);
    const links = [];
    const linkPair = (record, label) => {
      links.push({label:label + ' request', index:record.request});
      if (record.result != null) links.push({label:label + ' result', index:record.result});
    };
    linkPair(check, 'Child check');
    const details = ['Child attempt ' + check.attempt + ' · ' + check.command + ' · ' +
      (check.directory || 'Directory unspecified') + '.', compare(link.scopes, check)];
    if (check.gap) details.push(check.gap);
    for (const [edit, label] of [[check.before,'Preceding edit'], [check.after,'Later edit'], [check.overlap,'Overlapping edit']]) {
      if (!edit) continue;
      linkPair(edit, label);
      details.push(label + ' in child · ' + (edit.outcome?.status || 'outcome unknown') + '.');
    }
    details.push('Open Workspace revisions to compare recorded order. A shared workspace revision remains unproven. This check cannot verify the parent’s claim.');
    links.sort((a,b) => a.index - b.index);
    return {kind:'check', status, command:check.command, title:check.runner + ' ' + titles[status], detail:details.join(' '),
      tone:status === 'failed' || check.after ? 'warning' : 'neutral', links};
  });
  return {items, gaps:report.skipped ? ['Some child tool requests were outside supported formats.'] : []};
}
