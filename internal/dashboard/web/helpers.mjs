export const providerName = agent => ({codex:'Codex', claude:'Claude Code', rovo:'Rovo', copilot:'Copilot CLI'}[agent] || agent);
export const providerIcon = agent => ({codex:'›_', claude:'✳', rovo:'R', copilot:'C'}[agent] || '◇');

export function visibleSessions(sessions, provider, query, hours, now = Date.now()) {
  const needle = query.trim().toLowerCase();
  return sessions.filter(s => (provider === 'all' || s.agent === provider) &&
    (hours === 'all' || (hours === 'updates' ? ['new','snapshot'].includes(sessionActivity(s, true, now).kind) : Date.parse(s.last_activity) >= now - Number(hours) * 3600000)) &&
    (!needle || [s.title, s.project, s.session_id, s.path, s.directory, s.agent, s.context?.agent_id, s.context?.agent_path, s.context?.name, s.context?.subagent_kind].some(v => (v || '').toLowerCase().includes(needle))));
}

export const RECENT_UPDATE_MS = 2 * 60 * 1000;
export function sessionActivity(session, connected = true, now = Date.now()) {
  if (!connected) return {kind: 'disconnected', label: 'Observer disconnected', detail: 'Reconnect the dashboard to observe further activity.'};
  if (session.status === 'unavailable') return {kind: 'unavailable', label: 'Source unavailable', detail: 'The transcript cannot currently be read.'};
  if (session.status === 'degraded') return {kind: 'unavailable', label: 'Snapshot unreadable', detail: session.source_detail || 'The last accepted snapshot is retained while the current save is unreadable.'};
  if (session.status === 'indexing') return {kind: 'indexing', label: 'Indexing history', detail: 'Reading earlier records; this is not live agent activity.'};
  if (session.capture_mode === 'snapshot_observation') {
    const changed = now - Date.parse(session.snapshot_updated_at);
    if (changed >= 0 && changed < RECENT_UPDATE_MS) return {kind:'snapshot', label:'Snapshot changed', detail:'A different saved snapshot was accepted. This can include pruning or replayed history; it does not prove new execution or process liveness.'};
    return {kind:'quiet', label:'Saved snapshot', detail:'Observing saved snapshot replacements. Quiet files do not establish whether Rovo is running or waiting.'};
  }
  const elapsed = now - Date.parse(session.last_update_at);
  if (elapsed >= 0 && elapsed < RECENT_UPDATE_MS) return {kind: 'new', label: 'New activity', detail: `A new message, tool or turn event was observed ${age(session.last_update_at, now)}. This does not confirm process liveness.`};
  const fileElapsed = now - Date.parse(session.last_activity);
  if (fileElapsed >= 0 && fileElapsed < RECENT_UPDATE_MS) return {kind: 'recent-file', label: 'Recent file activity', detail: 'The source was recently modified or discovered. No recent new conversation event has been observed.'};
  return {kind: 'quiet', label: 'No recent updates', detail: 'No new conversation event observed in the last 2 minutes. The agent may still be working or waiting.'};
}
export function prettyContent(content, depth = 0) {
  if (depth > 4 || typeof content !== 'string') return String(content ?? '');
  let data;
  try { data = JSON.parse(content); } catch { return content; }
  if (typeof data === 'string') return prettyContent(data, depth + 1);
  if (Array.isArray(data) && data.length && data.every(x => x && typeof x.text === 'string')) return data.map(x => prettyContent(x.text, depth + 1)).join('\n\n');
  if (data && typeof data === 'object' && !Array.isArray(data)) {
    // Decode a payload only when no sibling information would be hidden.
    const keys = Object.keys(data);
    if (keys.length === 1 && ['cmd', 'command', 'output', 'text'].includes(keys[0]) && typeof data[keys[0]] === 'string') return prettyContent(data[keys[0]], depth + 1);
  }
  return JSON.stringify(data, null, 2);
}
export function age(when, now = Date.now()) {
  const minutes = Math.max(0, Math.floor((now - Date.parse(when)) / 60000));
  if (!Number.isFinite(minutes)) return 'unknown';
  if (minutes < 1) return 'just now';
  if (minutes < 60) return `${minutes}m ago`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)}h ago`;
  return `${Math.floor(minutes / 1440)}d ago`;
}

export function relatedSessions(sessions, selectedID) {
  const selected = sessions.find(s => s.id === selectedID);
  if (!selected) return [];
  const index = new Map();
  const identifiers = s => [s.session_id, s.group_id, s.context?.parent_thread_id].filter(Boolean);
  for (const s of sessions) {
    if (s.agent !== selected.agent) continue;
    for (const key of identifiers(s)) {
      if (!index.has(key)) index.set(key, []);
      index.get(key).push(s);
    }
  }
  const queued = new Set([selected.id]), expanded = new Set(), queue = [selected];
  for (let i = 0; i < queue.length; i++) {
    for (const key of identifiers(queue[i])) {
      if (expanded.has(key)) continue;
      expanded.add(key);
      for (const s of index.get(key) || []) {
        if (!queued.has(s.id)) { queued.add(s.id); queue.push(s); }
      }
    }
  }
  return queue.sort((a,b) => Number(!!a.context?.parent_thread_id) - Number(!!b.context?.parent_thread_id) || a.id.localeCompare(b.id));
}

// Native IDs can be provider-wide; paths and names are family-local.
export function resolveReference(sessions, current, target, type = 'auto', direct = false) {
  if (!target || !current) return {status:'unavailable', session:null};
  const candidates = direct ? sessions.filter(s => s.agent === current.agent && s.id !== current.id && s.context?.parent_thread_id === current.session_id) : relatedSessions(sessions, current.id);
  const unique = matches => ({status:matches.length === 1 ? 'resolved' : matches.length ? 'ambiguous' : 'unavailable', session:matches.length === 1 ? matches[0] : null});
  if (type !== 'path') {
    const ids = (direct ? candidates : sessions.filter(s => s.agent === current.agent)).filter(s => [s.session_id,s.context?.agent_id].includes(target));
    if (ids.length || type === 'id') return unique(ids);
  }
  const names=candidates.filter(s => [s.context?.agent_path,s.context?.name].includes(target));
  if(names.length) return unique(names);
  if (direct) return unique([]);
  const parentIDs = new Set(candidates.filter(s => s.context?.agent_path?.slice(0,s.context.agent_path.lastIndexOf('/')) === target).map(s => s.context?.parent_thread_id).filter(Boolean));
  return unique(candidates.filter(s => parentIDs.has(s.session_id) || (!target.includes('/') && s.context?.agent_path?.split('/').pop() === target)));
}
export function resolveTarget(sessions, current, target) {return resolveReference(sessions,current,target).session;}

export function filterEvents(events, kind, query) {
  const needle = query.trim().toLowerCase();
  function matchesKind(e) {
    if (kind === 'all') return true;
    if (kind === 'coordination') return e.coordination || e.communication || e.kind.startsWith('subagent.');
    if (kind === 'failures' || kind === 'recorded-failures') {
      if (!e.error && e.outcome?.status !== 'failure') return false;
      return kind === 'failures' || (!e.inherited && !e.checkpoint_replay &&
        ['tool.result', 'hook.summary', 'api.error'].includes(e.kind));
    }
    return e.kind.startsWith(kind);
  }
  return events.filter(e => matchesKind(e) &&
    (!needle || [e.content, e.tool, e.call_id, e.detail, e.coordination?.target, e.communication?.author, e.communication?.recipient].some(v => (v || '').toLowerCase().includes(needle))));
}

// One launch may carry both a native ID and a path. Never merge conflicting
// references into multiple children or resolve a path using a display name.
export function linkedChildren(sessions, parent, result) {
  if (!parent?.session_id || !(result.related_agent_ids?.length || result.related_agent_paths?.length)) return [];
  const parents = sessions.filter(s => s.agent === parent.agent && s.session_id === parent.session_id &&
    (parent.agent !== 'claude' || s.context?.parent_thread_id !== parent.session_id));
  if (parents.length !== 1 || parents[0].id !== parent.id) return [];
  let child;
  for (const [refs, type] of [[result.related_agent_ids || [], 'id'], [result.related_agent_paths || [], 'path']]) {
    for (const ref of refs) {
      const match = resolveReference(sessions, parent, ref, type, true).session;
      if (!match || (child && match !== child)) return [];
      if (type === 'path' && match.context?.agent_path !== ref) return [];
      if (type === 'id' && parent.agent === 'claude' && match.context?.agent_id !== ref) return [];
      child = match;
    }
  }
  return child ? [child] : [];
}

// Only use a complete, paired spawn input for this label. The child's first
// message can be inherited context, and a launch receipt can be just an ID.
export function spawnInstruction(links) {
  if (links.length !== 1) return '';
  const request = links[0].result.request;
  if (!request?.captured || request.clipped) return '';
  try {
    const input = JSON.parse(request.content);
    const task = input?.message ?? input?.prompt;
    return typeof task === 'string' ? task.trim() : '';
  } catch { return ''; }
}

export function toolEvidence(metrics) {
  if (metrics?.tool_calls == null || metrics.tool_results == null) return [{label: 'Tool counts unavailable'}];
  const count = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;
  const evidence = [{label: count(metrics.tool_calls, 'tool call')}, {label: count(metrics.tool_results, 'result')}];
  // failure_evidence also includes API and hook errors. Never derive successes
  // or pending work by subtracting result counts from request counts.
  if (metrics.reported_errors) evidence.push({label: count(metrics.reported_errors, 'failed tool result'), warning: true});
  if (metrics.unknown_outcomes) evidence.push({label: count(metrics.unknown_outcomes, 'unknown outcome')});
  if (metrics.partial) evidence.push({label: 'Partial coverage', warning: true});
  return evidence;
}

// Project one source only. A parent's current total isn't a baseline for a
// worker, and separate transcripts can include the same inherited work.
export function workerUsage({agent, metrics = {}, context = {}}) {
  if (agent !== 'codex' && agent !== 'claude') return null;
  const count = n => Number.isSafeInteger(n) && n >= 0 ? n : null;
  const codex = agent === 'codex';
  const usage = metrics.usage || {};
  const cost = metrics.reported_stats?.estimated_cost_usd;
  const estimate = !codex && Number.isFinite(cost) && cost >= 0 ? cost : null;
  const inherited = codex && Boolean(context.parent_thread_id || context.forked_from_id ||
    context.history_start_ordinal != null || metrics.inherited_records || context.subagent_kind ||
    (context.agent_path && context.agent_path !== '/root'));
  const counters = [
    ['Input', count(usage.input_tokens)],
    ['Cache read', count(usage.cached_input_tokens)],
    [codex ? 'Reasoning output' : 'Cache write', count(codex ? usage.reasoning_output_tokens : usage.cache_write_input_tokens)],
    ['Output', count(usage.output_tokens)],
  ];
  const total = count(usage.total_tokens);
  const available = total != null || counters.some(([,value]) => value != null);
  return {
    available, total, counters, estimate, inherited,
    basis: ({
      codex_thread_cumulative:'Codex cumulative thread usage',
      codex_token_count:'Codex cumulative token count',
      claude_message_totals:'Claude message totals',
    })[metrics.usage_basis] || 'Usage basis unavailable',
    note: codex ?
      'Input includes cache reads. A cumulative report can include earlier work; it is not a worker-only delta.' :
      'Input excludes cache reads and writes. Only messages with usage reports contribute.',
  };
}

export function parentFollowupTarget(sessions, child, answer) {
  if (!['codex','claude'].includes(child?.agent)) return {reason:'Parent follow-up matching supports Codex agent messages and Claude foreground/background returns. Other return formats are unavailable.'};
  if (!answer?.answer_hash) return {reason:'Parent follow-up matching needs a complete captured answer. Start with --include-content; incomplete records cannot be matched.'};
  const claude = child.agent === 'claude';
  if (claude && (!child.context?.agent_id || child.parent_evidence !== 'Claude transcript directory layout')) return {reason:'Claude follow-up needs a native child agent ID and its owning parent transcript.'};
  const parents = sessions.filter(s => s.agent === child.agent && s.session_id === child.context?.parent_thread_id && s.id !== child.id && (!claude || (!s.context?.agent_id && !s.context?.parent_thread_id)));
  if (parents.length !== 1) return {reason:parents.length ? 'Multiple parent sources have this identity; no unique parent can be selected.' : 'Parent source is not available in observed sessions.'};
  const copies = sessions.filter(s => s.agent === child.agent && (claude ? s.context?.agent_id === child.context.agent_id && s.context?.parent_thread_id === child.context.parent_thread_id : s.session_id === child.session_id));
  if (!child.session_id || copies.length !== 1) return {reason:'Child identity is missing or has multiple sources; no unique child can be selected.'};
  return {parent:parents[0], query:{child:child.id, answer:answer.answer_hash}};
}

// Group IDs collect related sources; only an unambiguous parent ID nests them.
// The endpoint bounds this to 100 nodes. Never silently invent an edge.
export function agentForest(sessions) {
  const nodes = sessions.map(session => ({session, children: [], parent: null, note: ''}));
  const native = new Map();
  for (const node of nodes) {
    const key = `${node.session.agent}:${node.session.session_id}`;
    if (!native.has(key)) native.set(key, []);
    native.get(key).push(node);
  }
  for (const node of nodes) {
    const parentID = node.session.context?.parent_thread_id;
    if (!parentID) continue;
    let matches = native.get(`${node.session.agent}:${parentID}`) || [];
    // Claude child files can retain the main conversation's session ID.
    // Their layout-derived parent identifies them as children, not candidates
    // for the main source that owns that same ID.
    if (node.session.agent === 'claude') matches = matches.filter(candidate => candidate.session.context?.parent_thread_id !== parentID);
    if (matches.length === 1 && matches[0] !== node) node.parent = matches[0];
    else node.note = matches.length > 1 ? `Ambiguous parent source: ${parentID}` : matches[0] === node ? 'Invalid self-parent link' : `Parent not in this view: ${parentID}`;
  }
  for (const node of nodes) {
    const seen = new Set([node]);
    for (let parent = node.parent; parent; parent = parent.parent) {
      if (seen.has(parent)) { node.parent = null; node.note = 'Cycle in recorded parent links'; break; }
      seen.add(parent);
    }
  }
  const roots = [];
  for (const node of nodes) { if (node.parent) node.parent.children.push(node); else roots.push(node); }
  return roots;
}

const titleSources = {
	window_request: 'Excerpt from a user request in the selected snapshot window; earlier requests may be omitted',
  metadata: 'Title from separately observed Rovo metadata.json; not an atomic transcript update',
  custom: 'Session name set in the agent (custom title)',
  ai: 'Title generated by the agent (AI title)',
  request: 'Excerpt from the first recorded user request',
};
export function titleSourceLabel(source) { return titleSources[source] || 'No recorded title available'; }

// Unrecognized record types are expected as agent formats evolve: they are
// counted but are not read errors. Everything else (invalid or oversized
// records, unavailable or rewritten sources, limits) is a problem to inspect.
export function splitDiagnostics(diagnostics = {}) {
  const problems = [], unrecognized = [];
  for (const [key, count] of Object.entries(diagnostics)) (key.startsWith('record.unsupported') ? unrecognized : problems).push([key, count]);
  const byCount = (a, b) => b[1] - a[1] || a[0].localeCompare(b[0]);
  problems.sort(byCount); unrecognized.sort(byCount);
  const sum = rows => rows.reduce((total, [, count]) => total + count, 0);
  return {problems, unrecognized, problemTotal: sum(problems), unrecognizedTotal: sum(unrecognized)};
}
