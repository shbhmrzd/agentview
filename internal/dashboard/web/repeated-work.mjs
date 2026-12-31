// Analyze a single, unfiltered history read in source order. Return indices
// into that exact array. Neither arguments nor call IDs leave the analysis.
const maxEvents = 10000;
const bounded = (text, limit) => typeof text === 'string' && text.length > 0 && text.length <= limit;

function toolKind({tool:name, source, native_type}) {
  if (name === 'bash' && source.kind === 'snapshot' && native_type === 'response:tool-call') return 'command';
  if (['Bash', 'exec_command', 'functions.exec_command', 'shell_command'].includes(name)) return 'command';
  if (['Read', 'read_file', 'functions.read_file'].includes(name)) return 'file read';
  return 'tool';
}

function oneRead(events) {
  const first = events[0]?.source;
  const snapshot = first?.kind === 'snapshot';
  if (!first?.path || !(first.generation > 0) ||
      (snapshot ? !first.revision : first.kind !== 'jsonl' || !first.reader_id)) return false;
  const ids = new Set();
  let last = -1;
  for (const {id, source} of events) {
    if (!bounded(id, 256) || ids.has(id) || source?.path !== first.path || source.kind !== first.kind ||
        source.generation !== first.generation || source.reader_id !== first.reader_id ||
        source.revision !== first.revision) return false;
    ids.add(id);
    // Claude can emit multiple content blocks from a single JSONL record.
    const position = snapshot ? source.item_index : source.offset;
    if (!Number.isSafeInteger(position) || position < 0 || position < last || (snapshot && position === last)) return false;
    last = position;
  }
  return true;
}

// Count every occurrence, including calls whose arguments are hidden. A late
// duplicate invalidates an apparent earlier link. Never pair by call ID alone.
function indexCalls(events) {
  const calls = new Map();
  function add(id, role, index) {
    if (!bounded(id, 4096)) return;
    if (!calls.has(id)) calls.set(id, {});
    const call = calls.get(id);
    call[role] = call[role] == null ? index : -1;
  }
  events.forEach((e, i) => {
    if (e.kind === 'tool.requested') add(e.call_id, 'request', i);
    if (e.kind === 'tool.result') add(e.call_id, 'result', i);
    if (e.kind === 'message.assistant') {
      for (const id of e.preceding_calls || []) add(id, 'reply', i);
    }
  });
  return calls;
}

export function requestEvidence(events) {
  const calls = indexCalls(events);
  return index => evidence(events, calls, index);
}

// Only compare hints on the original records, never the session's current
// directory. The result can contradict a request but cannot supply a missing
// request hint. Empty means no hint; null cannot be matched.
export function recordedContext(request, result) {
  const dir = request.context_cwd ?? '';
  if (result?.context_cwd && result.context_cwd !== dir) return null;
  if (dir === '') return '';
  return bounded(dir, 512) && dir.startsWith('/') && !/[\x00-\x1f\x7f]|\/\/|\/\.{1,2}(?:\/|$)/.test(dir) ? dir : null;
}

function evidence(events, calls, request) {
  const e = events[request], call = calls.get(e.call_id);
  const item = {request, result:null, reply:null, outcome:'unknown', gap:'', retryCandidate:false, between:null};
  if (!call) item.gap = 'Missing or oversized call ID.';
  else if (call.request !== request || call.result === -1 || e.correlation_status === 'ambiguous') {
    item.gap = 'Reused call ID. No unique result can be selected.';
  } else if (call.result == null) item.gap = 'No result in this history window.';
  else {
    const result = events[call.result];
    if (call.result <= request || result.correlation_status !== 'paired' || result.partial_record ||
        result.request?.id !== e.id || result.request.call_id !== e.call_id) {
      item.gap = 'The recorded result has no verified link to this request.';
    } else {
      item.result = call.result;
      if (result.error || result.outcome?.status === 'failure') item.outcome = 'failure';
      else if (result.outcome?.status === 'success') item.outcome = 'success';
      if (call.reply > call.result) item.reply = call.reply;
      else item.gap = 'No unique following reply linked in this history window.';
    }
  }
  return item;
}

export function analyzeRepeatedWork(events, {includeContent = false, partial = false, includeSingles = false} = {}) {
  const report = {groups:[], compactions:[], unavailable:0, warnings:[], analyzed:0};
  const {warnings} = report;
  if (events.length > maxEvents || (events.length && !oneRead(events))) {
    warnings.push('Select up to 10,000 distinct events in source order from a single history read.');
    return report;
  }
  report.analyzed = events.length;
  if (partial) warnings.push('Coverage is partial. Other requests, results or messages may be missing.');
  if (events[0]?.source.kind === 'snapshot') warnings.push('Saved snapshot only. Replayed work may be present.');
  if (!includeContent) warnings.push('Exact request matching needs --include-content. Context markers remain available.');
  const calls = indexCalls(events), groups = new Map();
  let remaining = 8 * 1024 * 1024;
  let partialMarker = false;
  events.forEach((e, index) => {
    if (e.kind === 'context.compacted') {
      report.compactions.push(index);
      if (e.partial_record) partialMarker = true;
    }
    if (e.kind !== 'tool.requested') return;
    if (!includeContent || !e.captured || e.clipped || e.partial_record || !bounded(e.tool, 256) ||
        !bounded(e.content, Math.min(remaining, 256 * 1024)) || !e.content.trim() || e.content.trim() === 'null') {
      report.unavailable++;
      return;
    }
    remaining -= e.content.length;
    // Keep the original text, including whitespace, quoting and duplicate
    // JSON keys. Parsing then re-encoding can erase meaningful differences.
    const key = JSON.stringify([e.tool, e.content]);
    if (!groups.has(key)) groups.set(key, {tool:e.tool, kind:toolKind(e), occurrences:[]});
    const {occurrences} = groups.get(key);
    const previous = occurrences.at(-1);
    const item = evidence(events, calls, index);
    if (previous) {
      item.between = {start:previous.request + 1, end:index};
      if (previous.outcome === 'failure' && previous.result < index &&
          calls.get(e.call_id)?.request === index && e.correlation_status === 'pending') {
        const before = recordedContext(events[previous.request], events[previous.result]);
        item.retryCandidate = before !== null && before === recordedContext(e, events[item.result]);
        if (!item.retryCandidate) item.gap = [item.gap, 'Directory context changed or is incomplete.'].filter(Boolean).join(' ');
      }
    }
    occurrences.push(item);
  });
  report.groups = [...groups.values()].filter(group => includeSingles || group.occurrences.length > 1);
  if (partialMarker) warnings.push('Some compaction markers come from partial record headers.');
  if (includeContent && report.unavailable) warnings.push('Some requests lack complete tool names or arguments, or exceed matching limits.');
  return report;
}

// Only inspect the selected boundary in this validated read. Adjacent markers,
// including partial headers, fence off other segments. Never rematch payloads.
export function compactionEvidence(events, report, marker) {
  const position = report.compactions.indexOf(marker);
  if (position < 0 || report.analyzed !== events.length) return null;
  const start = report.compactions[position - 1] ?? -1;
  const end = report.compactions[position + 1] ?? events.length;
  function nearest(step) {
    const side = {user:null, usage:null};
    for (let i = marker + step; i > start && i < end; i += step) {
      if (events[i].kind === 'message.user') side.user ??= i;
      if (events[i].kind === 'usage.snapshot') side.usage ??= i;
      if (side.user != null && side.usage != null) break;
    }
    return side;
  }
  const matches = [];
  for (const {tool, occurrences} of report.groups) {
    let before;
    for (const item of occurrences) {
      if (item.request <= start) continue;
      if (item.request >= end) break;
      if (item.request < marker) before = item;
      else {
        if (before) matches.push({tool, before, after:item});
        break;
      }
    }
  }
  matches.sort((a,b) => a.after.request - b.after.request);
  return {before:nearest(-1), after:nearest(1), matches};
}
