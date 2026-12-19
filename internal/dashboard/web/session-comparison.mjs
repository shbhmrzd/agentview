// Compare two explicitly selected, unfiltered history windows. Locations
// belong to those arrays, while model and usage come from the source index.
const counters = [
  ['input_tokens', 'Input tokens'],
  ['cached_input_tokens', 'Cache reads'],
  ['cache_write_input_tokens', 'Cache writes'],
  ['output_tokens', 'Output tokens'],
  ['reasoning_output_tokens', 'Reasoning output'],
  ['total_tokens', 'Total tokens'],
];
const counter = n => Number.isSafeInteger(n) && n >= 0 ? n : null;

function summarize({session, events, partial}, label, warnings) {
  const {context = {}, metrics = {}, snapshot_coverage:coverage} = session;
  const snapshot = session.capture_mode === 'snapshot_observation';
  const metricsPartial = session.status !== 'watching' || metrics.partial !== false ||
    metrics.unsupported_records !== 0 || snapshot;
  const inherited = counter(metrics.inherited_records);
  const fork = Boolean(context.forked_from_id || context.parent_thread_id || inherited);
  const side = {
    model:context.model || null, effort:context.effort || null, basis:metrics.usage_basis || null,
    usageAt:metrics.usage_at || null, inherited, fork, metricsPartial,
    partial:Boolean(partial || coverage?.omitted_before || coverage?.omitted_after),
    tools:[], failures:[], compactions:[], available:false,
  };
  if (snapshot) warnings.push(label + ' is a saved snapshot. Replayed activity may be present.');
  else if (metricsPartial) warnings.push(label + ' has incomplete indexed metrics.');
  if (fork) warnings.push(label + ' may include inherited work in reported usage.');
  const first = events?.[0]?.source;
  const positions = new Set();
  let last = -1;
  // History gets its own reader. Its generation cannot be equated with
  // the live index generation. Require one ordered read of the selected path.
  const valid = Array.isArray(events) && events.length > 0 && events.length <= 10000 &&
    first?.path && first.path === session.path &&
    (snapshot ? first.kind === 'snapshot' && first.revision && first.revision === session.snapshot_revision :
      first.kind === 'jsonl' && first.reader_id) &&
    events.every(({source, id}) => {
      if (!id || positions.has(id) || source?.path !== first.path || source.kind !== first.kind ||
          source.generation !== first.generation || source.reader_id !== first.reader_id ||
          source.revision !== first.revision) return false;
      positions.add(id);
      const position = snapshot ? source.item_index : source.offset;
      if (!Number.isSafeInteger(position) || position < 0 || position < last || (snapshot && position === last)) return false;
      last = position;
      return true;
    });
  if (!valid) {
    side.partial = true;
    warnings.push(label + ' history unavailable. Load up to 10,000 events in source order from one read.');
    return side;
  }
  side.available = true;
  events.forEach((event, index) => {
    if (event.kind === 'tool.requested') side.tools.push(index);
    if (event.kind === 'context.compacted') side.compactions.push(index);
    if (['tool.result','api.error','hook.summary'].includes(event.kind) &&
        (event.error || event.outcome?.status === 'failure')) side.failures.push(index);
    if (event.partial_record) side.partial = true;
  });
  if (side.partial) warnings.push(label + ' history is partial. Counts cover only the loaded events.');
  return side;
}

function firstDifference(a, b, left, right) {
  if (!left.available || !right.available) return null;
  const common = Math.min(left.tools.length, right.tools.length);
  for (let position = 0; position < common; position++) {
    const l = left.tools[position], r = right.tools[position];
    const x = a.events[l].tool, y = b.events[r].tool;
    if (!x || !y) return null;
    if (x !== y) return {position, left:l, right:r};
  }
  // An absent suffix might simply fall on the next page.
  if (left.partial || right.partial || left.tools.length === right.tools.length) return null;
  return {position:common, left:left.tools[common] ?? null, right:right.tools[common] ?? null};
}

function sameBasis(a, b, left, right) {
  if (a.agent !== b.agent || a.capture_mode !== 'file_observation' || b.capture_mode !== 'file_observation' ||
      left.basis !== right.basis || left.metricsPartial || right.metricsPartial || left.fork || right.fork ||
      left.inherited === null || right.inherited === null) return false;
  if (a.agent === 'codex') return ['codex_thread_cumulative', 'codex_token_count'].includes(left.basis);
  return a.agent === 'claude' && left.basis === 'claude_message_totals';
}

export function compareSessions(a, b) {
  const warnings = [];
  const left = summarize(a, 'Left', warnings), right = summarize(b, 'Right', warnings);
  const x = a.session, y = b.session;
  const duplicate = x.id === y.id || x.path === y.path ||
    (x.agent === y.agent && x.session_id && x.session_id === y.session_id);
  if (duplicate) warnings.push('The selections share a source or native identity. They may include the same work.');
  const compatible = !duplicate && sameBasis(x, y, left, right);
  if (!compatible) warnings.push('Usage differences need distinct sources, complete indexed metrics and the same supported provider and counter basis.');
  const usage = counters.map(([key, label]) => {
    const l = counter(x.metrics?.usage?.[key]), r = counter(y.metrics?.usage?.[key]);
    const comparable = compatible && l !== null && r !== null;
    return {key, label, left:l, right:r, comparable, delta:comparable ? r - l : null};
  });
  return {left, right, usage, warnings, firstToolDifference:firstDifference(a, b, left, right)};
}
