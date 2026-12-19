import {parseOTLP, MAX_OTLP_BYTES} from './otlp.mjs';
import {analyzeTrace} from './trace-analysis.mjs';
import {mountChecks} from './trace-checks.mjs';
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
const title = s => s.name || s.tool || s.operation.replaceAll('_', ' ');
const duration = ms => {
  if (ms === null) return 'Unknown';
  if (ms > 0 && ms < 0.001) return Math.round(ms * 1e6) + ' ns';
  if (ms >= 1000) return Number((ms / 1000).toFixed(3)) + ' s';
  return Number(ms.toFixed(3)) + ' ms';
};
let records, graph, current, includeContent, loadId = 0;
const groups = new Map(), byKey = new Map(), incoming = new Map();

function showFile(text, content, demo = false) {
  const data = parseOTLP(text, {includeContent: content});
  if (!data.spans.length) throw Error(data.warnings.join(' '));
  records = data;
  includeContent = content;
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
  $('mode').textContent = demo ? 'Interactive demo · Synthetic data' :
    (includeContent ? 'Local export · Content enabled' : 'Local export · Metadata only');
  $('title').textContent = demo ? 'Why did the discount test fail?' : 'Trace explorer';
  $('intro').textContent = demo ? 'Inspect the failed read, follow the linked retry and check the final answer.' :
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
    metric('Recorded window', duration(t.elapsedMs), t.timed + ' of ' + t.total + ' spans timed'),
    metric('Providers', known.size || 'Unknown', rows.filter(s => s.provider === 'unknown').length + ' spans unspecified'),
    metric('Tool calls', t.toolTotal, t.toolTimed + ' with timing'),
    metric('Tool overlap', duration(t.overlapMs), '2+ tools active together'),
    metric('Span errors', errors, rows.filter(s => s.status === 'unset').length + ' statuses unset')
  );
  const notes = [...records.warnings.map(w => 'File · ' + w), ...graph.warnings.map(w => 'Trace · ' + w)];
  if (records.duplicates) notes.push('Repeated records collapsed: ' + records.duplicates);
  if (records.omitted) notes.push('Records omitted: ' + records.omitted);
  $('coverage').hidden = !notes.length;
  $('coverage').querySelector('summary').textContent = 'Coverage notes (' + notes.length + ') · ' + (notes[0] || '');
  $('coverage').querySelector('ul').replaceChildren(...notes.map(note => create('li',note)));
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
  if (row.durationMs !== null) {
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
  const cost = create('span', duration(row.durationMs), 'duration');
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
  link.append(create('small',identity));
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
  pair('Start offset', duration(row.startMs));
  pair('Duration', duration(row.durationMs));
  if (row.inputTokens !== null || row.outputTokens !== null) {
    pair('Tokens', (row.inputTokens ?? '?') + ' in · ' + (row.outputTokens ?? '?') + ' out');
  }
  panel.append(info);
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
    panel.append(create('p','Metadata only. Enable content and reopen the file to see available names and payloads.', 'unavailable'));
  }
  const links = create('div',null,'refs');
  if (row.parentKey) links.append(reference('Parent',row.parentKey));
  for (const key of row.links) links.append(reference('Links to', key));
  for (const key of incoming.get(row.key) ?? []) links.append(reference('Linked from',key));
  if (links.childElementCount) panel.append(create('h4','Recorded connections'), links);
  mountChecks(panel, row);
  const source = create('details',null,'source');
  source.append(create('summary','Source evidence'));
  for (const [name, value] of [['Location',row.source],['Trace ID',row.traceId],['Span ID',row.spanId],
    ['Start (Unix ns)',row.start],['End (Unix ns)',row.end]]) {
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
$('open').onclick = () => $('trace-file').click();
$('trace-file').onchange = async event => {
  const file = event.target.files[0];
  if (!file) return;
  const id = ++loadId;
  const content = $('with-content').checked;
  event.target.value = '';
  $('with-content').checked = false;
  try {
    if (file.size > MAX_OTLP_BYTES) throw Error('File exceeds 8 MiB.');
    const text = await file.text();
    if (id === loadId) showFile(text, content);
  } catch (err) {
    if (id !== loadId) return;
    $('error').textContent = 'Could not import. ' + (err instanceof DOMException ? 'File unavailable.' : err.message) +
      ' The previous view is still displayed.';
    $('error').hidden = false;
  }
};
function demo() {
  loadId++;
  $('with-content').checked = false;
  showFile(demoTrace, true, true);
}
$('demo').onclick = demo;
demo();
