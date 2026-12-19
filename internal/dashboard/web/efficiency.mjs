import {analyzeTrace} from './trace-analysis.mjs';

const modelOps = new Set(['chat','text_completion','generate_content','embeddings']);
const reads = new Set(['read_file','read_artifact','Read']);
const tokenFields = [['inputTokens','Input'], ['cachedInputTokens','Cache read'], ['outputTokens','Output']];

// Labels in the OTLP projection may have been shortened to 128 characters.
// Never merge counters or classify repeats using a possibly clipped identity.
const named = value => typeof value === 'string' && value !== 'unknown' && /^[A-Za-z0-9_.:/-]{1,127}$/.test(value);
const nanos = row => BigInt(row.end) - BigInt(row.start);
const ms = n => n === null ? 'Unknown' : Number((Number(n) / 1e6).toPrecision(6)) + ' ms';
const count = n => Number.isSafeInteger(n) && n >= 0;

function usage(rows) {
  const groups = new Map();
  for (const row of rows) {
    const provider = named(row.provider) ? row.provider : null;
    const model = named(row.model) ? row.model : null;
    const key = JSON.stringify([provider, model]);
    if (!groups.has(key)) groups.set(key, {provider, model, rows:[]});
    groups.get(key).rows.push(row);
  }
  return Array.from(groups.values(), ({provider, model, rows}) => {
    const tokens = {};
    for (const [field] of tokenFields) {
      const available = rows.filter(row => (!row.usageBasis || row.usageBasis === 'incremental') && count(row[field]));
      // Preserve zero, never report a partial sum as a complete measurement.
      const total = provider && (model || rows.length === 1) && available.length === rows.length ?
        available.reduce((sum, row) => sum + BigInt(row[field]), 0n).toString() : null;
      tokens[field] = {available:available.length, total};
    }
    return {provider, model, tokens, calls:rows.length};
  });
}

function toolEvidence(rows) {
  const byKey = new Map(rows.map(row => [row.key, row]));
  const signatures = new Map();
  let labelled = 0, retries = 0, readable = 0, repeated = 0;
  for (const row of rows) {
    if (!named(row.tool) || !named(row.provider)) continue;
    labelled++;
    // Links alone cannot prove retry intent. Require a separate failed call
    // with the same provider and tool, ending before this attempt starts.
    row.possibleRetry = row.links.some(key => {
      const earlier = byKey.get(key);
      return key !== row.key && earlier?.status === 'error' && earlier.tool === row.tool && earlier.provider === row.provider &&
        earlier.durationMs !== null && row.durationMs !== null && BigInt(earlier.end) <= BigInt(row.start);
    });
    if (row.possibleRetry) retries++;
    if (!reads.has(row.tool) || !row.input.trim() || row.inputClipped) continue;
    readable++;
    const signature = JSON.stringify([row.provider, row.tool, row.input]);
    const previous = signatures.get(signature);
    if (previous) {
      previous.matchingRead = row.matchingRead = true;
      repeated++;
    }
    signatures.set(signature, row);
  }
  return {labelled, retries, readable, repeated};
}

// Work is scoped to one loaded trace, never to links or to inherited rows.
// An outer model/tool operation can repeat usage from a nested call. Only
// terminal operations of each kind are candidates for the respective totals.
function traceMetrics(spans, answerKey) {
  const {rows} = analyzeTrace(spans);
  const byKey = new Map(rows.map(row => [row.key, row]));
  let timeGap = false;
  for (const row of rows) {
    const parent = byKey.get(row.parentKey);
    row.excluded = parent?.excluded || (row.workOrigin !== 'current' && row.workOrigin) || null;
    if (row.excluded) continue;
    if (row.relation === 'missing' || row.relation === 'cycle') {
      row.excluded = 'Unresolved parent';
      timeGap = true;
      continue;
    }
    if (row.durationMs === null) row.timeGap = 'Missing or invalid interval';
    else if (parent && parent.durationMs !== null &&
        (BigInt(row.start) < BigInt(parent.start) || BigInt(row.end) > BigInt(parent.end))) {
      row.timeGap = 'Interval outside parent';
    }
    if (row.timeGap) timeGap = true;
  }
  if (byKey.get(answerKey).excluded) return null;
  const current = rows.filter(row => !row.excluded);
  const models = [], tools = [];
  for (const row of rows.slice().reverse()) {
    const parent = byKey.get(row.parentKey);
    const model = modelOps.has(row.operation), tool = row.operation === 'execute_tool';
    if (parent) {
      if (model || row.containsModel) parent.containsModel = true;
      if (tool || row.containsTool) parent.containsTool = true;
    }
    if (row.excluded) continue;
    if (model && !row.containsModel) models.push(row);
    if (tool && !row.containsTool) tools.push(row);
    row.wrapper = (model && row.containsModel) || (tool && row.containsTool);
  }
  const complete = current.filter(row => row.durationMs !== null);
  let elapsed = null;
  if (!timeGap) {
    const first = current.reduce((a,b) => BigInt(a.start) < BigInt(b.start) ? a : b);
    const last = current.reduce((a,b) => BigInt(a.end) > BigInt(b.end) ? a : b);
    elapsed = BigInt(last.end) - BigInt(first.start);
  }
  const timed = tools.filter(row => row.durationMs !== null);
  const toolSum = timed.length && timed.length === tools.length ?
    timed.reduce((sum, row) => sum + nanos(row), 0n) : null;
  const attempts = [...models, ...tools];
  const known = attempts.filter(row => row.status !== 'unset');
  const hints = toolEvidence(tools);
  const evidence = rows.map(row => ({
    key:row.key, spanId:row.spanId, operation:row.operation, status:row.status, source:row.source,
    duration:row.durationMs === null ? null : nanos(row), excluded:row.excluded, wrapper:row.wrapper,
    retry:row.possibleRetry, read:row.matchingRead, basis:row.usageBasis, timeGap:row.timeGap,
    provider:row.provider, model:row.model,
    counts:tokenFields.map(([field]) => row[field] ?? '?').join(' / '),
  }));
  return {
    elapsed, complete:complete.length, included:current.length, skipped:rows.length-current.length,
    toolSum, timed:timed.length, tools:tools.length, ...hints, calls:attempts.length,
    known:known.length, errors:known.filter(row => row.status === 'error').length,
    units:usage(models), evidence,
  };
}

export function compareEfficiency(records, book, pairs = book.report().pairs) {
  const traces = new Map(), byKey = new Map(), assigned = new Map();
  for (const row of records.spans) {
    if (!traces.has(row.traceId)) traces.set(row.traceId, []);
    traces.get(row.traceId).push(row);
    byKey.set(row.key, row);
    if (book.get(row.key)?.task) assigned.set(row.traceId, (assigned.get(row.traceId) || 0) + 1);
  }
  const eligible = [], gaps = [];
  for (const {task, outcome, keys} of pairs) {
    if (!keys) { gaps.push({task, reason:outcome}); continue; }
    const [a,b] = keys.map(key => byKey.get(key));
    if (a.traceId === b.traceId || assigned.get(a.traceId) !== 1 || assigned.get(b.traceId) !== 1) {
      gaps.push({task, reason:'Requires one assessed answer in each of two distinct traces'});
      continue;
    }
    const runs = [a,b].map(row => {
      const metrics = traceMetrics(traces.get(row.traceId), row.key);
      const {version, verdict} = book.get(row.key);
      return metrics && {...metrics, version, verdict, traceId:row.traceId, answer:row.key};
    });
    if (runs.includes(null)) {
      gaps.push({task, reason:'Answer belongs to inherited, replayed or unclassified work'});
      continue;
    }
    const {criterion, rubric, judge} = book.get(a.key);
    eligible.push({task, criterion, rubric, judge, outcome, runs});
  }
  return {eligible, gaps};
}

function node(tag, text) {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  return el;
}

function button(text, key, jump) {
  const link = node('button', text);
  link.type = 'button';
  link.className = 'link';
  link.onclick = () => jump(key);
  return link;
}

function renderPair(container, pair, traces, jump) {
  const {task, runs, criterion, rubric, judge} = pair;
  const table = node('table');
  const header = table.insertRow();
  const column = text => {
    const th = node('th', text);
    th.scope = 'col';
    header.append(th);
  };
  column('Recorded');
  for (const r of runs) column(r.version + ' · Trace ' + traces.get(r.traceId));
  const metric = (name, display) => {
    const tr = table.insertRow();
    const th = node('th', name);
    th.scope = 'row';
    tr.append(th);
    for (const run of runs) tr.insertCell().append(display(run));
  };
  table.createCaption().textContent = task + ' · Rubric ' + rubric + ' · ' + judge + ' · ' + criterion;
  metric('Answer', r => button(r.verdict === 'supported' ? 'Supported' : 'Contradicted', r.answer, jump));
  metric('Elapsed', r => ms(r.elapsed) + ' · ' + r.complete + '/' + r.included + ' timed');
  metric('Tool sum', r => r.tools ? ms(r.toolSum) + ' · ' + r.timed + '/' + r.tools + ' timed' : 'No tools');
  metric('Failed calls', r => (r.known ? r.errors + '/' + r.known + ' known' : 'Status unavailable') + ' · ' + r.calls + ' calls');
  metric('Possible retries', r => r.labelled ? r.retries + '/' + r.labelled + ' labelled tools' : 'No labelled tools');
  metric('Repeated reads', r => r.readable ? r.repeated + '/' + r.readable + ' comparable reads' : 'No comparable reads');
  metric('Work excluded', r => String(r.skipped));
  const names = new Map();
  for (const r of runs) for (const unit of r.units) {
    // Without both identities, show the individual measurement on its
    // own line. Never treat two unknown tokenizers as equivalent.
    const side = unit.provider && unit.model ? '' : r.version;
    const key = JSON.stringify([side, unit.provider, unit.model]);
    if (!names.has(key)) names.set(key, {unit, sides:new Map()});
    names.get(key).sides.set(r, unit);
  }
  for (const {unit, sides} of names.values()) {
    const id = (unit.provider || 'Unknown provider') + ' · ' + (unit.model || 'Unknown model');
    metric(id + ' · tokens', run => {
      if (!sides.has(run)) return '—';
      const group = sides.get(run);
      const cell = node('div');
      for (const [field, label] of tokenFields) {
        const {total, available} = group.tokens[field];
        cell.append(node('small', label + ' ' + (total ?? '?') + ' · ' + available + '/' + group.calls));
      }
      return cell;
    });
  }
  container.append(table);
  for (const run of runs) {
    const details = node('details');
    details.append(node('summary', run.version + ' · Source spans (' + run.evidence.length + ')'));
    for (const row of run.evidence) {
      const notes = [row.operation, row.status, ms(row.duration)];
      if (row.excluded) notes.push('Excluded · ' + row.excluded);
      if (row.timeGap) notes.push(row.timeGap);
      if (row.wrapper) notes.push('Wrapper omitted from call totals');
      if (row.retry) notes.push('Possible retry');
      if (row.read) notes.push('Matching read');
      if (modelOps.has(row.operation)) {
        notes.push(row.provider + ' · ' + (row.model || 'Unknown model'));
        notes.push((row.basis || 'per span') + ' · in/cache/out ' + row.counts);
      } else if (row.counts !== '? / ? / ?') notes.push('Non-model usage excluded');
      const link = button(row.spanId + ' · ' + notes.join(' · '), row.key, jump);
      link.title = row.source;
      details.append(link);
    }
    container.append(details);
  }
}

export function appendEfficiency(container, records, book, pairs, traces, jump) {
  const panel = node('details');
  panel.className = 'efficiency';
  panel.append(node('summary', 'Compare trace efficiency'));
  panel.ontoggle = () => {
    if (!panel.open || !panel.isConnected || panel.childElementCount > 1) return;
    const {eligible, gaps} = compareEfficiency(records, book, pairs);
    panel.append(node('p', eligible.length + '/' + pairs.length + ' tasks have distinct graded trace pairs. ' +
      records.duplicates + ' duplicates collapsed · ' + records.omitted + ' records omitted.'));
    if (gaps.length) {
      const excluded = node('details');
      excluded.append(node('summary', 'Tasks outside comparison (' + gaps.length + ')'));
      for (const gap of gaps) excluded.append(node('small', gap.task + ' · ' + gap.reason));
      panel.append(excluded);
    }
    if (!eligible.length) return;
    const supported = i => eligible.filter(pair => pair.runs[i].verdict === 'supported').length + '/' + eligible.length;
    panel.append(node('p', 'Supported criteria · A ' + supported(0) + ' · B ' + supported(1)),
      node('small', 'Whole loaded traces. Elapsed assumes aligned clocks and complete parent intervals. Tool durations can overlap.'),
      node('small', '? means unavailable and — means a different unit. Only matching providers and models can share totals. Cache reads are part of input. Cumulative snapshots stay separate. No price or savings inferred.'));
    const view = node('div');
    if (eligible.length > 1) {
      const select = node('select');
      select.setAttribute('aria-label', 'Compare task');
      for (const pair of eligible) select.append(node('option', pair.task));
      select.onchange = () => {
        view.replaceChildren();
        renderPair(view, eligible[select.selectedIndex], traces, jump);
      };
      panel.append(select);
    }
    panel.append(view);
    renderPair(view, eligible[0], traces, jump);
  };
  container.append(panel);
}
