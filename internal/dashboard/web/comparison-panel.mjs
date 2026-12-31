import {recordedChecks} from './check-evidence.mjs';
import {compareSessions} from './session-comparison.mjs';
import {requestEvidence} from './repeated-work.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';

function el(tag,text,css) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (css) node.className = css;
  return node;
}
function button(text, handler) {
  const b = el('button',text);
  b.onclick = handler;
  return b;
}

function records(events, indices, label, provenance, evidence, annotate) {
  const box = el('details');
  const summary = el('summary',label + ' · ' + indices.length);
  box.append(summary);
  const controls = el('div',null,'inv-actions');
  const entry = el('div');
  const first = button('Previous',() => show(cursor-1));
  const next = button('Next',() => show(cursor+1));
  const count = el('span');
  controls.append(first,count,next);
  let cursor = 0;
  function show(i) {
    cursor = i;
    const event = events[indices[i]];
    count.textContent = (i+1) + ' of ' + indices.length;
    first.disabled = !i;
    next.disabled = i+1 >= indices.length;
    entry.replaceChildren(el('strong',(event.tool || event.kind) + ' · Event ' + (indices[i]+1)));
    if (annotate) entry.append(annotate(indices[i]));
    if (event.outcome?.status) entry.append(el('p','Recorded outcome · ' + event.outcome.status));
    entry.append(el('pre',event.captured ? event.content || '(empty)' : 'Content unavailable'),provenance(event));
    if (event.clipped) entry.append(el('p','Content truncated.'));
    if (event.kind !== 'tool.requested') return;
    const pair = evidence(indices[i]);
    const result = events[pair.result];
    if (result) {
      entry.append(el('h4','Paired result · ' + (result.outcome?.status || 'outcome unknown')),
        el('pre',result.captured ? result.content || '(empty)' : 'Content unavailable'),provenance(result));
      if (result.clipped) entry.append(el('p','Result truncated.'));
    } else entry.append(el('p',pair.gap));
  }
  if (indices.length) {
    box.append(controls,entry);
    box.ontoggle = () => { if (box.open) show(cursor); else entry.replaceChildren(); };
  } else return el('p',summary.textContent);
  return box;
}

function checkPanel(input, side, provenance, includeContent, evidence) {
  const {events} = input;
  const {checks,edits,gaps,skipped} = recordedChecks({...input,partial:side.partial}, {includeContent,evidence});
  const group = el('div',null,'cmp-checks');
  for (const gap of gaps) group.append(el('p',gap,'inv-gap'));
  if (skipped) group.append(el('p',skipped + ' unsupported or incomplete shell or edit requests excluded.'));
  if (!checks.length && !edits.length) {
    if (!gaps.length) group.append(el('p','No direct checks recognized in this read.'));
    return group;
  }
  const lookup = new Map([...checks,...edits].map(item => [item.request,item]));
  const find = index => lookup.get(index);
  const outcome = item => item.outcome ? item.outcome.status + ' · ' + item.outcome.basis : 'outcome unknown';
  const link = (item,label) => records(events,[item.request],label + ' · Event ' +
    (item.request+1) + ' · ' + outcome(item),provenance,find);
  if (checks.length) group.append(records(events,checks.map(c => c.request),checks.every(c => c.runner === 'Go') ? 'Go checks' : 'Test checks',provenance,find,index => {
    const check = find(index);
    const box = el('div');
    box.append(el('p','Attempt ' + check.attempt + ' · ' + check.command),
      el('p','Requested directory · ' + (check.directory || 'Unknown')),
      el('p',check.runner + ' scope · ' + check.target + (check.run ? ' · Name filter ' + check.run : '')),
      el('p','Tool outcome · ' + outcome(check)));
    if (check.contextDirectory === null) box.append(el('p','Directory context changed or is incomplete.','inv-gap'));
    else if (!check.directory && check.contextDirectory) box.append(el('p','Recorded context · ' + check.contextDirectory));
    const counts = [];
    for (const [key,label] of [['noFiles','no test files'],['noTests','no tests to run'],
      ['cached','cached'],['ok','ok'],['failed','FAIL']]) {
      if (check.lines?.[key]) counts.push(label + ' × ' + check.lines[key]);
    }
    box.append(el('p',counts.length ? (check.runner === 'Go' ? 'Package lines · ' : 'Summary lines · ') + counts.join(' · ') :
      'No supported test summary available.'));
    if (check.overlap) {
      box.append(el('p','Order unknown. An edit request overlaps this check or has no supported outcome.','inv-gap'),
        link(check.overlap,'Overlapping edit request'));
    } else if (check.ordered) {
      if (check.before) box.append(link(check.before,'Earlier edit request'));
      if (check.after) {
        box.append(link(check.after,'Later edit request'));
        if (check.repeat != null) box.append(link(find(check.repeat),'Same command after edit tool returned'));
      } else box.append(el('p','No later supported edit request observed in this read.'));
    } else box.append(el('p','Order relative to edits unknown.','inv-gap'));
    return box;
  }));
  if (edits.length) group.append(records(events,edits.map(e => e.request),'Edit requests',provenance,find));
  return group;
}

function render(panel,a,b,provenance,name,includeContent) {
  const report = compareSessions(a,b);
  panel.replaceChildren(el('h3','Session comparison'));
  panel.append(el('p','Frozen reads in source order. Each history and its indexed counters can have different observation boundaries.'));
  if (includeContent) panel.append(el('p','Checks show recorded requests and test summaries. A successful tool or exit cannot prove tests ran. Edit requests may leave files unchanged. Workspace revisions and order across agents remain unknown.'));
  for (const warning of report.warnings) panel.append(el('p',warning,'inv-gap'));
  const diff = report.firstToolDifference;
  panel.append(el('h4',diff ? 'First different tool name or sequence length · Step ' + (diff.position+1) :
    'No confirmed difference in loaded tool names'));
  const grid = el('div',null,'cmp-grid');
  for (const [key,input] of [['left',a],['right',b]]) {
    const side = report[key];
    const column = el('section');
    const field = value => value || 'Unavailable';
    column.append(el('strong',name(input.session)),
      el('p','Model · ' + field(side.model) + '   /   Effort · ' + field(side.effort)),
      el('p','History · ' + field(input.readAt) + (side.partial ? ' · Partial' : '')),
      el('p','Usage · ' + field(side.basis) + (side.usageAt ? ' · ' + side.usageAt : '')));
    if (side.available) {
      const evidence = requestEvidence(input.events);
      if (diff) {
        const idx = diff[key];
        column.append(idx === null ? el('p','Sequence ended') :
          records(input.events,[idx],input.events[idx].tool + ' at step ' + (diff.position+1),provenance,evidence));
      }
      column.append(checkPanel(input,side,provenance,includeContent,evidence),
        records(input.events,side.tools,'Tool requests',provenance,evidence),
        records(input.events,side.failures,'Recorded failures',provenance),
        records(input.events,side.compactions,'Context changes',provenance));
    } else column.append(el('p','History unavailable'));
    grid.append(column);
  }
  panel.append(grid,el('h4','Indexed usage · Right minus left'));
  const table = el('table');
  const header = el('tr');
  for (const text of ['Counter','Left','Right','Difference']) header.append(el('th',text));
  table.append(header);
  for (const item of report.usage) {
    const row = el('tr');
    row.append(el('th',item.label));
    for (const value of [item.left,item.right,item.delta]) row.append(el('td',value == null ? '—' : value.toLocaleString()));
    table.append(row);
  }
  panel.append(table,el('p','A dash means unavailable or incomparable. Token counts cannot establish quality or cost.'));
}

// Manual pin identities come from the investigation. Never compare across a
// changed source, even when its dashboard slot or native session ID is reused.
export function createComparison({api, host, identity, name, provenance, includeContent = () => false}) {
  let controller, scope;
  const results = el('section',null,'cmp-results');
  const note = el('p');
  note.setAttribute('role','status');
  const selectors = ['Left','Right'].map(label => {
    const select = el('select');
    select.setAttribute('aria-label',label + ' pinned session');
    select.onchange = reset;
    return select;
  });
  const compare = button('Compare pins',run);
  const hide = button('Close comparison',reset);
  const actions = el('div',null,'inv-actions');
  actions.append(...selectors,compare,hide);
  let sources = [];
  function reset() {
    controller?.abort();
    results.replaceChildren();
    note.textContent = '';
    hide.hidden = true;
    compare.disabled = selectors[0].value === selectors[1].value;
    compare.textContent = 'Compare pins';
  }
  async function run() {
    reset();
    const picked = selectors.map(s => sources[s.selectedIndex]);
    if (picked.some(s => !s) || picked[0] === picked[1]) return;
    controller = new AbortController();
    const {signal} = controller;
    hide.hidden = false;
    note.textContent = 'Reading two unfiltered histories…';
    compare.disabled = true;
    try {
      const [a,b] = await Promise.all(picked.map(async session =>
        ({session,...await loadWorkHistory(api,session,signal)})));
      if (signal.aborted) return;
      render(results,a,b,provenance,name,includeContent());
      note.textContent = '';
      compare.textContent = 'Refresh comparison';
    } catch (error) {
      if (!signal.aborted) {
        note.textContent = error instanceof HistoryOwnerError ? error.message :
          'Both pinned sources must be readable. Refresh the pins or try again.';
        results.replaceChildren();
        controller.abort();
      }
    } finally {
      if (controller?.signal === signal) compare.disabled = selectors[0].value === selectors[1].value;
    }
  }
  return {
    clear() { scope = undefined; sources = []; reset(); host.replaceChildren(); },
    update(available) {
      sources = available;
      const next = JSON.stringify([includeContent(),sources.map(identity)]);
      if (scope === next) return;
      reset();
      scope = next;
      host.replaceChildren();
      if (sources.length < 2) return;
      selectors.forEach((select,i) => {
        select.replaceChildren(...sources.map((s,index) => new Option(name(s),String(index))));
        select.selectedIndex = i;
      });
      reset();
      host.append(actions,note,results);
    }
  };
}
