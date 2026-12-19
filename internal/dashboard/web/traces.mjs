import {parseOTLP, MAX_OTLP_BYTES} from './otlp.mjs';
import {analyzeTrace} from './trace-analysis.mjs';
import {mountChecks} from './trace-checks.mjs';
import {parseBundle, serializeBranch, MAX_BUNDLE_BYTES} from './trace-bundle.mjs';
import {appendSDKEvidence} from './sdk-evidence.mjs';
import {mountWaitAnalysis} from './wait-analysis.mjs';
import {createAssessments} from './assessments.mjs';
import {demoTrace} from './trace-demo.mjs';

const $ = id => document.getElementById(id);
const create = (tag, text, css) => {
  const el = document.createElement(tag);
  if (text != null) el.textContent = text;
  if (css) el.className = css;
  return el;
};
const names = {openai:'OpenAI', anthropic:'Anthropic', xai:'xAI', unknown:'Unspecified'};
const provider = s => Object.hasOwn(names, s.provider) ? names[s.provider] : s.provider;
const title = s => isBranch ? s.spanId : s.name || s.tool || s.operation.replaceAll('_', ' ');
const duration = ms => {
  if (ms === null) return 'Unknown';
  if (ms > 0 && ms < 0.001) return Math.round(ms * 1e6) + ' ns';
  if (ms >= 1000) return Number((ms / 1000).toFixed(3)) + ' s';
  return Number(ms.toFixed(3)) + ' ms';
};
let assessments, records, graph, current, includeContent, isBranch, loadId = 0;
const groups = new Map(), byKey = new Map(), incoming = new Map();

function showFile(text, content, kind = 'otlp') {
  const demo = kind === 'demo', branch = kind === 'branch';
  const data = branch ? parseBundle(text) : parseOTLP(text, {includeContent: content});
  if (!data.spans.length) throw Error(data.warnings.join(' '));
  $('branch-preview').close();
  records = data;
  isBranch = branch;
  includeContent = !branch && content;
  assessments = includeContent ? createAssessments(records, jump) : null;
  groups.clear();
  byKey.clear();
  incoming.clear();
  for (const span of records.spans) {
    if (!groups.has(span.traceId)) groups.set(span.traceId, []);
    groups.get(span.traceId).push(span);
    byKey.set(span.key, span);
    for (const key of span.links) {
      if (!incoming.has(key)) incoming.set(key, []);
      incoming.get(key).push(span.key);
    }
  }
  $('sample').hidden = !demo;
  $('preview-branch').hidden = isBranch;
  $('mode').textContent = demo ? 'Interactive demo · Synthetic data' :
    isBranch ? 'Redacted branch · Local replay' :
    (includeContent ? 'Local export · Content enabled' : 'Local export · Metadata only');
  $('title').textContent = demo ? 'Why did the discount test fail?' : isBranch ? 'Branch replay' : 'Trace explorer';
  $('intro').textContent = demo ? 'Inspect the failed read, follow the linked retry and check the final answer.' :
    isBranch ? 'Aliases and relative times only. The original source may contain additional gaps. See coverage notes.' :
    records.spans.length + ' spans in ' + groups.size + (groups.size === 1 ? ' trace.' : ' traces. Select one workflow at a time.');
  $('demo').textContent = demo ? 'Reset demo' : 'Return to demo';
  $('trace').replaceChildren();
  let n = 0;
  for (const key of groups.keys()) {
    const errors = groups.get(key).filter(s => s.status === 'error').length;
    const count = errors ? ' · ' + errors + (errors === 1 ? ' error' : ' errors') : '';
    const option = create('option', 'Trace ' + ++n + ' · ' + key.slice(0, 8) + count);
    option.value = key;
    $('trace').append(option);
  }
  $('trace').hidden = groups.size === 1;
  $('report').hidden = false;
  $('error').hidden = true;
  openTrace(records.spans.find(s => s.status === 'error')?.traceId ?? $('trace').value);
}

function openTrace(id, target) {
  $('trace').value = id;
  graph = analyzeTrace(groups.get(id), byKey);
  const {rows, timing: t} = graph;
  const errors = rows.filter(s => s.status === 'error').length;
  const known = new Set(rows.map(s => s.provider).filter(s => s !== 'unknown'));
  const metric = (label, value, note) => {
    const box = create('div');
    box.append(create('span',label), create('strong',value), create('small',note));
    return box;
  };
  $('metrics').replaceChildren(
    metric('Recorded window', duration(t.elapsedMs), t.timed + ' of ' + t.total + ' spans timed' +
      (t.total < rows.length ? ' · ' + (rows.length - t.total) + ' excluded' : '')),
    metric('Providers', known.size || 'Unknown', rows.filter(s => s.provider === 'unknown').length + ' spans unspecified'),
    metric('Tool calls', t.toolTotal, t.toolTimed + ' with timing'),
    metric('Tool overlap', duration(t.overlapMs), '2+ tools active together'),
    metric('Span errors', errors, rows.filter(s => s.status === 'unset').length + ' statuses unset')
  );
  const notes = [...records.warnings.map(w => 'File · ' + w), ...graph.warnings.map(w => 'Trace · ' + w)];
  if (records.duplicates) notes.push('Repeated records collapsed: ' + records.duplicates);
  if (isBranch) notes.push('Loaded spans outside this branch: ' + records.omitted);
  else if (records.omitted) notes.push('Records omitted: ' + records.omitted);
  $('coverage').hidden = !notes.length;
  $('coverage').querySelector('summary').textContent = 'Coverage notes (' + notes.length + ') · ' + (notes[0] || '');
  $('coverage').querySelector('ul').replaceChildren(...notes.map(note => create('li',note)));
  mountWaitAnalysis($('wait-analysis'), graph, {jump, duration, records});
  $('axis').replaceChildren(create('span','0'),create('span',duration(t.elapsedMs)));
  $('step').max = rows.length;
  $('find-error').disabled = !errors;
  $('spans').replaceChildren(...rows.map((row, i) => spanButton(row, i, t.elapsedMs)));
  $('spans').scrollTop = 0;
  const first = target ? rows.findIndex(s => s.key === target) : rows.findIndex(s => s.status === 'error');
  reveal(rows.length, Math.max(first, 0));
}

function spanButton(row, index, extent) {
  const button = create('button', null, 'span');
  const type = row.operation === 'execute_tool' ? 'tool' : row.operation === 'invoke_agent' ? 'agent' : 'model';
  button.dataset.kind = type;
  button.dataset.status = row.status;
  const left = create('span',null,'label');
  left.style.paddingInlineStart = Math.min(row.depth, 5) * 12 + 'px';
  const text = create('span',null,'name');
  text.append(create('strong',title(row)), create('small',provider(row) + ' · ' + row.operation.replaceAll('_',' ')));
  left.append(create('span', row.status === 'error' ? '!' : row.depth ? '↳' : '◆', 'mark'), text);
  const track = create('span',null,'track');
  if (row.excluded) {
    track.textContent = row.excluded;
  } else if (row.durationMs !== null && row.startMs === null) {
    track.textContent = 'Clock gap';
  } else if (row.durationMs !== null) {
    const bar = create('span');
    const start = extent ? 100 * row.startMs / extent : 0;
    bar.style.left = start + '%';
    if (start === 100) bar.classList.add('at-end');
    bar.title = 'Offset ' + duration(row.startMs) + ' · Duration ' + duration(row.durationMs);
    bar.style.width = (extent ? 100 * row.durationMs / extent : 0) + '%';
    track.append(bar);
  } else {
    track.textContent = 'No interval';
  }
  const cost = create('span', row.excluded ? 'Excluded' : duration(row.durationMs), 'duration');
  if (row.status === 'error') cost.append(create('small','Error'));
  button.append(left,track,cost);
  button.title = title(row) + ' · ' + row.status + ' · ' + row.spanId;
  button.onclick = () => {
    select(index);
    if (matchMedia('(max-width: 1000px)').matches) {
      $('inspect-title').focus({preventScroll:true});
      $('inspect-title').closest('section').scrollIntoView({block:'start'});
    }
  };
  return button;
}

// Reveal complete spans, never a simulated wall clock or an inferred execution.
function reveal(count, index) {
  $('step').value = count;
  $('count').textContent = count + ' of ' + graph.rows.length;
  $('prev').disabled = $('start').disabled = count <= 1;
  $('next').disabled = $('all').disabled = count === graph.rows.length;
  Array.from($('spans').children).forEach((el, i) => { el.hidden = i >= count; });
  select(index ?? count - 1);
}

function jump(key) {
  const index = graph.rows.findIndex(s => s.key === key);
  if (index < 0) openTrace(byKey.get(key).traceId, key);
  else reveal(Math.max(index + 1, Number($('step').value)), index);
  if (matchMedia('(max-width: 1000px)').matches) {
    $('inspect-title').focus();
  } else {
    $('spans').children[current].focus({preventScroll:true});
  }
}

function reference(label, key) {
  const span = byKey.get(key);
  if (!span) return create('p',label + ' unavailable · ' + key, 'missing');
  const trace = Array.from(groups.keys()).indexOf(span.traceId) + 1;
  const identity = (groups.size > 1 ? 'Trace ' + trace + ' · ' : '') + span.spanId;
  const link = create('button', label + ' · ' + title(span) + ' ↗', 'link');
  if (!isBranch) link.append(create('small',identity));
  link.title = key;
  link.onclick = () => jump(key);
  return link;
}

function select(index) {
  current = index;
  const row = graph.rows[index];
  const list = $('spans');
  for (const child of list.children) child.removeAttribute('aria-current');
  const item = list.children[index];
  item.setAttribute('aria-current','true');
  const box = item.getBoundingClientRect(), area = list.getBoundingClientRect();
  if (box.top < area.top || box.bottom > area.bottom) list.scrollTop += box.top - area.top - area.height / 2;
  $('status').textContent = ({ok:'OK', error:'Error', unset:'Status unset'})[row.status];
  $('status').dataset.status = row.status;
  const panel = $('details');
  panel.replaceChildren(create('div', provider(row) + ' · ' + row.operation.replaceAll('_',' '), 'eyebrow'),
    create('h3', title(row)));
  const tool = row.operation === 'execute_tool';
  const info = create('dl');
  const pair = (name, value) => info.append(create('dt',name), create('dd',value));
  if (row.model) pair('Model', row.model);
  if (tool && row.tool) pair('Tool', row.tool);
  if (row.clockDomain !== undefined) pair('Clock domain', row.clockDomain ? 'File group ' + row.clockDomain : 'Invalid');
  if (row.excluded) pair('Excluded from timing', row.excluded + ' · this span or an ancestor');
  else pair('Start offset', duration(row.startMs));
  pair(row.excluded ? 'Source duration' : 'Duration', duration(row.durationMs));
  if (row.inputTokens !== null || row.outputTokens !== null) {
    pair('Tokens', (row.inputTokens ?? '?') + ' in · ' + (row.outputTokens ?? '?') + ' out');
  }
  panel.append(info);
  appendSDKEvidence(panel, row);
  if (row.relation === 'cycle') panel.append(create('p', 'Parent cycle. Ordering is uncertain.', 'missing'));
  if (row.invalidParent) panel.append(create('p', 'Invalid parent ID.', 'missing'));
  if (includeContent) {
    for (const [label, value, clipped] of [
      [tool ? 'Arguments' : 'Input', row.input, row.inputClipped],
      [tool ? 'Result' : 'Output', row.output, row.outputClipped]
    ]) {
      panel.append(create('h4',label + (clipped ? ' · Truncated' : '')), value ? create('pre',value) :
        create('p','No supported content recorded.', 'unavailable'));
    }
  } else {
    panel.append(create('p', isBranch ? 'Names, messages and payloads were removed from this file.' :
      'Metadata only. Enable content and reopen the file to see available names and payloads.', 'unavailable'));
  }
  const links = create('div',null,'refs');
  if (row.parentKey) links.append(reference('Parent',row.parentKey));
  for (const key of row.links) {
    links.append(reference(row.predecessors?.includes(key) ? 'Requires finish of' : 'Links to', key));
  }
  for (const key of incoming.get(row.key) ?? []) links.append(reference('Linked from',key));
  if (links.childElementCount) panel.append(create('h4','Recorded connections'), links);
  if (!isBranch) mountChecks(panel, row);
  assessments?.mount(panel, row);
  const source = create('details',null,'source');
  source.append(create('summary','Source evidence'));
  const relative = ns => ns === null ? null : String(Number(BigInt(ns) / 1000000n));
  const evidence = isBranch ?
    [['Location',row.source],['Span alias',row.spanId],['Start (relative ms)',relative(row.start)],['End (relative ms)',relative(row.end)]] :
    [['Location',row.source],['Trace ID',row.traceId],['Span ID',row.spanId],['Start (Unix ns)',row.start],['End (Unix ns)',row.end]];
  for (const [name, value] of evidence) {
    source.append(create('small',name),create('code',value || 'Unavailable'));
  }
  panel.append(source);
  panel.scrollTop = 0;
}

$('sample').href = URL.createObjectURL(new Blob([demoTrace], {type:'application/json'}));
$('back').onclick = () => $('spans').children[current].focus();
$('start').onclick = () => reveal(1);
$('trace').onchange = () => openTrace($('trace').value);
$('step').oninput = () => reveal(Number($('step').value));
$('prev').onclick = () => reveal(Number($('step').value) - 1);
$('next').onclick = () => reveal(Number($('step').value) + 1);
$('all').onclick = () => reveal(graph.rows.length);
$('find-error').onclick = () => {
  const rows = graph.rows;
  for (let offset = 1; offset <= rows.length; offset++) {
    const row = rows[(current + offset) % rows.length];
    if (row.status === 'error') return jump(row.key);
  }
};
const preview = $('branch-preview');
$('preview-branch').onclick = () => {
  if (isBranch) return;
  try {
    const compact = serializeBranch(records.spans, graph.rows[current].key, records);
    const data = JSON.parse(compact);
    // The schema is ASCII only. Avoid saving a formatted file too large to reopen.
    const pretty = JSON.stringify(data, null, 2);
    const text = pretty.length <= MAX_BUNDLE_BYTES ? pretty : compact;
    const counts = $('branch-counts');
    counts.replaceChildren();
    const pair = (label,value) => counts.append(create('dt',label), create('dd',value));
    pair('Spans included', data.spans.length + ' of ' + records.spans.length + ' loaded');
    pair('Loaded spans outside branch', data.omitted);
    pair('Parent outside branch or missing', data.omittedParent ? 'Yes' : 'No');
    pair('Links across boundary omitted', data.omittedLinks);
    pair('Included spans without a complete interval', data.spans.filter(s => s.endMs === null).length);
    pair('Original import records omitted', data.originalImport.omitted);
    pair('Original duplicates collapsed', data.originalImport.duplicates);
    pair('Original import warnings', data.originalImport.hasWarnings ? 'Yes' : 'No');
    $('branch-json').textContent = text;
    $('save-branch').onclick = () => {
      const link = create('a');
      link.href = URL.createObjectURL(new Blob([text], {type:'application/json'}));
      link.download = 'agentview-branch.json';
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
      preview.close();
    };
    preview.showModal();
    preview.scrollTop = $('branch-json').scrollTop = 0;
  } catch (err) {
    $('error').textContent = 'Could not preview. ' + err.message;
    $('error').hidden = false;
  }
};
$('cancel-branch').onclick = () => preview.close();
preview.onclose = () => {
  if (preview.open) return;
  $('branch-json').textContent = '';
  $('save-branch').onclick = null;
};

$('open').onclick = () => $('trace-file').click();
$('open-branch').onclick = () => $('branch-file').click();
$('trace-file').onchange = event => loadFile(event, 'otlp');
$('branch-file').onchange = event => loadFile(event, 'branch');
async function loadFile(event, kind) {
  const file = event.target.files[0];
  if (!file) return;
  const id = ++loadId;
  const content = kind === 'otlp' && $('with-content').checked;
  event.target.value = '';
  $('with-content').checked = false;
  try {
    if (kind === 'branch' && file.size > MAX_BUNDLE_BYTES) throw Error('Branch exceeds 256 KiB.');
    if (file.size > MAX_OTLP_BYTES) throw Error('File exceeds 8 MiB.');
    const text = await file.text();
    if (id === loadId) showFile(text, content, kind);
  } catch (err) {
    if (id !== loadId) return;
    $('error').textContent = 'Could not import. ' + (err instanceof DOMException ? 'File unavailable.' : err.message) +
      ' The previous view is still displayed.';
    $('error').hidden = false;
  }
}
function demo() {
  loadId++;
  $('with-content').checked = false;
  showFile(demoTrace, true, 'demo');
}
$('demo').onclick = demo;
demo();
