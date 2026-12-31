import {requestEvidence} from './repeated-work.mjs';
import {nativeOutcome} from './check-evidence.mjs';

const token = value => typeof value === 'string' && /^[a-f0-9]{32}$/.test(value);
// A changed turn can first appear on the request itself. An explicit
// marker, in contrast, is not part of either task.
function* taskBoundaries(events) {
  let turn;
  for (const [i,e] of events.entries()) {
    const explicit = e.kind === 'message.user' || e.kind === 'context.compacted' ||
      e.kind?.startsWith('turn.') || e.kind?.startsWith('agent.');
    if (explicit || (turn && e.turn_id && e.turn_id !== turn)) {
      yield {index:i, explicit};
      turn = null;
    }
    if (e.turn_id) turn = e.turn_id;
  }
}

// Task boundaries are in source order. Callers must check the offsets of
// adjacent blocks, which can share a native record with a prompt.
export function failureWindow(events, index) {
  let begin = 0, end = events.length;
  for (const {index:i, explicit} of taskBoundaries(events)) {
    if (i > index) { end = i; break; }
    begin = explicit ? i + 1 : i;
  }
  return {begin, end};
}

// Index one ordered read once, not once per pair of matching attempts.
export function retryBoundary(events) {
  const task = new Int32Array(events.length);
  const shared = new Map();
  let last = -1;
  for (const {index, explicit} of taskBoundaries(events)) {
    task.fill(last, Math.max(0,last), index);
    last = index;
    const offset = events[index].source.offset;
    if (explicit || events[index-1]?.source.offset === offset) shared.set(offset,index);
  }
  task.fill(last, Math.max(0,last));
  return (failed, next) => {
    for (const {request,result} of [failed,next]) {
      const end = result ?? request;
      const marker = shared.get(events[request].source.offset) ?? shared.get(events[end].source.offset);
      if (marker != null) return {index:marker, uncertain:true};
      if (task[request] !== task[end]) return {index:task[end], uncertain:true};
    }
    if (task[failed.request] !== task[next.request]) return {index:task[next.request], uncertain:false};
  };
}

// History's reader and generation are local to the new read. Never compare
// them to the live observer, or try to match a result by time or call ID.
function locate({session, events, owner_conflict}, ref) {
  if (!token(ref) || owner_conflict || !['codex','claude'].includes(session?.agent) ||
      session.capture_mode !== 'file_observation' || session.status !== 'watching' ||
      !session.path || !session.session_id?.trim() || !Array.isArray(events) || events.length > 10000) return -1;
  const first = events[0]?.source;
  if (!first?.reader_id || !Number.isSafeInteger(first.generation) || first.generation < 1) return -1;
  let last = -1, found = -1;
  const seen = new Set();
  for (const [i,e] of events.entries()) {
    const source = e?.source;
    if (!e?.id || typeof e.kind !== 'string' || seen.has(e.id) || source?.kind !== 'jsonl' || source.path !== session.path ||
        source.reader_id !== first.reader_id || source.generation !== first.generation ||
        !Number.isSafeInteger(source.offset) || source.offset < 0 || source.offset < last) return -1;
    seen.add(e.id);
    last = source.offset;
    if (e.failure_ref !== ref) continue;
    if (found !== -1 || e.inherited || e.checkpoint_replay || e.partial_record ||
        !['tool.result','hook.summary','api.error'].includes(e.kind) ||
        !(e.error || e.outcome?.status === 'failure')) return -1;
    found = i;
  }
  return found;
}

// An opaque group only has meaning in this read. If the server supplied
// groups, an absent group is a gap, never a reason to guess from a preview.
function input(event, useGroups, includeContent) {
  if (event.clipped || event.partial_record) return;
  if (useGroups) return token(event.input_group) ? event.input_group : undefined;
  if (includeContent !== true || !event.captured) return;
  const text = event.content;
  if (typeof text === 'string' && text.length <= 262144 && text.trim() && text.trim() !== 'null') return text;
}

function outcome(event) {
  const recorded = nativeOutcome(event);
  if (recorded) return recorded.status;
  // A script's outcome says nothing about tools called inside it.
  const {basis, status} = event.outcome || {};
  if (basis === 'native_script_completed; nested calls may have different outcomes' &&
      status === 'success' && !event.error) return 'success';
  if (basis === 'native_script_failed; not overall task outcome' && status === 'failure') return 'failure';
  return 'unknown';
}

// Compare attempts only within the task containing the selected failure.
// A parent and a worker, even in the same project, are separate reads.
export function failureRecovery(history, failureRef, {includeContent = false} = {}) {
  const index = locate(history, failureRef);
  const attempts = [];
  const answer = (status, title, detail) => ({index, status, title, detail, attempts});
  const uncertain = detail => answer('uncertain', 'Retry uncertain', detail);
  if (index < 0) return answer('stale', 'Failure unavailable',
    'No unique failure matched this history read. Refresh the source and select the failure again.');

  const {events, session} = history;
  const failed = events[index];
  if (failed.kind !== 'tool.result') return answer('not_applicable', 'No tool request to compare',
    'This record can show what followed, but it cannot identify a matching tool retry.');
  if (history.partial || history.limited || history.diagnostics || history.omitted ||
      events.some(e => e.inherited || e.checkpoint_replay || e.partial_record)) {
    return uncertain('This read has gaps or replayed records. Other attempts or results may be missing.');
  }

  const start = events.findIndex(e => e.id === failed.request?.id);
  const original = events[start];
  const native = session.agent === 'codex'
    ? ['response_item:function_call','response_item:custom_tool_call'].includes(original?.native_type)
    : original?.native_type === 'assistant';
  if (!native || !original.tool || original.kind !== 'tool.requested' || original.tool !== failed.tool) {
    return uncertain('A unique native tool request could not be established.');
  }

  const {begin, end} = failureWindow(events, index);
  if (start < begin || events[begin-1]?.source.offset === original.source.offset) {
    return uncertain('The request and failure do not have a clear order within one task.');
  }

  const evidence = requestEvidence(events);
  const resultType = session.agent === 'codex' ? original.native_type + '_output' : 'user';
  function attempt(request) {
    const {result} = evidence(request);
    const call = events[request], returned = events[result];
    if (call.correlation_status !== 'pending' || !returned || returned.native_type !== resultType ||
        returned.tool !== call.tool || returned.source.offset <= call.source.offset || result >= end ||
        events[end]?.source.offset === returned.source.offset) {
      return {request, result:null, outcome:'unknown'};
    }
    return {request, result, outcome:outcome(returned)};
  }
  const initial = attempt(start);
  if (initial.result !== index || initial.outcome !== 'failure') {
    return uncertain('The failed request or result is ambiguous, incomplete or out of order.');
  }
  attempts.push(initial);
  const useGroups = events.some(e => e.input_group != null);
  const key = input(original, useGroups, includeContent);
  if (!key) return uncertain('The complete input is unavailable for comparison.');

  let previous = -1;
  for (let i = begin; i < end; i++) {
    const call = events[i];
    if (call.kind !== 'tool.requested' || call.tool !== original.tool || call.native_type !== original.native_type) continue;
    const item = attempt(i);
    if (i < start && item.result != null && events[item.result].source.offset < original.source.offset) continue;
    const candidate = input(call, useGroups, includeContent);
    if (!candidate) return uncertain('A request to this tool lacks a complete input for comparison.');
    if (candidate !== key) continue;
    if (call.context_cwd !== original.context_cwd) return uncertain('The recorded working directory changed.');
    if (call.source.offset <= previous || item.result == null || events[begin-1]?.source.offset === call.source.offset) {
      if (i > start && call.source.offset > previous) attempts.push(item);
      return uncertain('Matching requests overlap or a unique later result is missing.');
    }
    previous = events[item.result].source.offset;
    if (i > start) attempts.push(item);
  }
  if (attempts.length === 1) return answer('no_retry', 'No matching retry recorded',
    'No later request with this tool and exact input appeared in the same task.');
  const latest = attempts.at(-1);
  if (latest.outcome === 'unknown') return uncertain('The last matching call has no supported outcome.');
  const detail = 'Same tool and exact recorded input. A tool outcome alone cannot verify the task or establish retry intent.';
  return latest.outcome === 'success'
    ? answer('succeeded', 'Last matching call succeeded', detail)
    : answer('failed_again', 'Last matching call failed again', detail);
}
