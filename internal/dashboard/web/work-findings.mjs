import {analyzeRepeatedWork, compactionEvidence} from './repeated-work.mjs';
import {providerName} from './helpers.mjs';

const identity = s => JSON.stringify([s.id, s.path, s.agent, s.session_id, s.reader_id, s.generation, s.snapshot_revision]);
const reader = s => JSON.stringify([s.path, s.kind, s.reader_id, s.generation, s.revision]);

export class HistoryOwnerError extends Error {
  constructor() { super('History has missing or conflicting session or agent identities. Inspect individual records in History.'); }
}

// Use a fresh unfiltered cursor. Its JSONL generation is local to this read,
// independent of the live observer. Saved snapshots have revision-scoped
// pairing within a single window, so never join adjacent snapshot pages.
export async function loadWorkHistory(api, session, signal, onProgress = () => {}, {consequences = false, usage = false} = {}) {
  const snapshot = session.capture_mode === 'snapshot_observation';
  const events = [];
  let cursor, readAt, scope, diagnostics = 0, remaining = 16 * 1024 * 1024;
  let limited = false, omitted = 0;
  for (let count = 1; count <= 25; count++) {
    signal.throwIfAborted();
    const params = new URLSearchParams({id:session.id});
    if (cursor) params.set('cursor', cursor);
    else if (consequences) params.set('consequences', '1');
    else if (usage && !snapshot && ['codex','claude'].includes(session.agent)) params.set('usage', '1');
    const page = await api('/api/history?' + params, signal);
    signal.throwIfAborted();
    if (page.owner_conflict) throw new HistoryOwnerError();
    const {source, snapshot_coverage:coverage} = page;
    if (!source?.path || source.path !== session.path || !page.read_at ||
        page.searching || Object.keys(page.query || {}).length ||
        (snapshot ? !coverage || source.kind !== 'snapshot' || !source.revision || source.revision !== session.snapshot_revision :
          coverage || source.kind !== 'jsonl' || !source.reader_id || page.page !== count)) throw Error();
    scope ??= reader(source);
    readAt ??= page.read_at;
    if (scope !== reader(source) || readAt !== page.read_at || !Array.isArray(page.events) ||
        page.events.length > 254 || page.events.some(e => reader(e.source) !== scope)) throw Error();
    // Bound retained metadata too, including repeated excerpts and source IDs.
    remaining -= JSON.stringify(page.events).length;
    if (remaining < 0) { limited = true; break; }
    events.push(...page.events);
    diagnostics += Object.values(page.diagnostic_counts || {}).reduce((sum,n) => sum + n, 0);
    onProgress(events.length);
    if (snapshot) {
      omitted = coverage.omitted_before + coverage.omitted_after;
      break;
    }
    cursor = page.next_cursor;
    if (!cursor) break;
    if (count === 25) limited = true;
  }
  return {events, readAt, diagnostics, limited, omitted, partial:limited || diagnostics > 0 || omitted > 0};
}

function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}
function button(label, action) {
  const node = el('button', label);
  node.onclick = action;
  return node;
}
function choices(label, labels) {
  const select = el('select');
  select.setAttribute('aria-label', label);
  labels.forEach((text,i) => select.add(new Option(text, String(i))));
  return select;
}

function usageText(event) {
  const basis = {
    codex_thread_cumulative:'Codex thread total (input includes cache reads)',
    codex_token_count:'Codex token count (input includes cache reads)',
    claude_message:'Claude message (input excludes cache reads and writes)',
  }[event.usage_basis];
  const counters = [];
  for (const [key, label] of [['input','input'], ['cached_input','cache read'], ['cache_write_input','cache write'],
    ['output','output'], ['reasoning_output','reasoning output'], ['total','total']]) {
    const value = event.usage[key + '_tokens'];
    if (Number.isSafeInteger(value) && value >= 0) counters.push(`${label} ${value}`);
  }
  const capacity = Number.isSafeInteger(event.context_window) && event.context_window > 0 ?
    ` · Recorded context capacity: ${event.context_window} tokens` : '';
  return `${basis || 'Provider report'} · Tokens: ${counters.join(', ') || 'unavailable'}${capacity}`;
}

function renderFindings(container, history, includeContent, provenance) {
  const {events, partial, diagnostics, limited, omitted} = history;
  const report = analyzeRepeatedWork(events, {includeContent, partial});
  if (report.analyzed !== events.length) throw Error();
  const {warnings, groups, compactions} = report;
  if (limited) warnings.push('Read limit reached. Later events are excluded.');
  if (diagnostics) warnings.push(diagnostics + (diagnostics === 1 ? ' source diagnostic omitted.' : ' source diagnostics omitted.'));
  if (omitted) warnings.push(omitted + ' parts outside the saved window.');
  if (report.unavailable) warnings.push(report.unavailable + (report.unavailable === 1 ? ' request excluded from matching.' : ' requests excluded from matching.'));
  if (warnings.length) container.append(el('p', warnings.join(' '), 'wf-warning'));

  const methods = el('details', null, 'wf-method');
  methods.append(el('summary', 'How findings are matched'),
    el('p', 'Same tool and exact, complete argument text. A possible retry follows an earlier paired failure. Repetition alone cannot establish intent, a loop or waste. Only recorded request links supply outcomes. A following reply shows chronology and may refer to multiple results.'));
  const layout = el('div', null, 'wf-layout');
  const list = el('div', null, 'wf-list'), detail = el('section', null, 'wf-detail');
  detail.tabIndex = -1;
  detail.setAttribute('aria-label', 'Finding details');
  layout.append(list, detail);
  container.append(methods, layout);

  // Navigate by occurrence position in this read. A fresh call-ID search
  // could resolve to other records after an append or replacement.
  function inspect(index, activate = () => {}) {
    activate(index);
    const e = events[index];
    const row = el('div', null, 'wf-row');
    const prev = button('← Previous event', () => show(index - 1, 0));
    const next = button('Next event →', () => show(index + 1, 1));
    prev.disabled = index === 0;
    next.disabled = index === events.length - 1;
    row.append(prev, el('span', 'Event ' + (index + 1) + ' of ' + events.length), next);
    const body = el('article', null, 'wf-event');
    const show = (i, focus) => {
      const entry = inspect(i, activate);
      body.replaceWith(entry);
      const buttons = entry.querySelectorAll('button');
      (buttons[focus].disabled ? buttons[1-focus] : buttons[focus]).focus();
    };
    body.append(row, el('h4', e.kind + (e.tool ? ' · ' + e.tool : '')));
    if (e.kind === 'usage.snapshot' && e.usage) body.append(el('p', usageText(e)));
    if (e.outcome) body.append(el('p', 'Outcome · ' + e.outcome.status +
      (e.outcome.exit_code == null ? '' : ' · exit ' + e.outcome.exit_code) + ' · ' + e.outcome.basis));
    if (e.gap || e.detail) body.append(el('p', e.gap || e.detail));
    if (e.partial_record) body.append(el('p', 'Partial record. Only the header was observed.', 'wf-warning'));
    if (includeContent && e.captured) {
      const text = e.content || '(empty)';
      body.append(el('pre', text.slice(0, 32768)));
      if (e.clipped || text.length > 32768) body.append(el('p', 'Preview truncated. Inspect History for available content.'));
    } else if (!includeContent) body.append(el('p', 'Content hidden.'));
    body.append(provenance(e));
    return body;
  }

  function showGroup(group) {
    const items = group.occurrences;
    const choose = choices('Occurrence', items.map((item,i) =>
      'Occurrence ' + (i + 1) + ' · ' + item.outcome + (item.retryCandidate ? ' · Possible retry' : '')));
    const pane = el('div');
    detail.replaceChildren(el('h3', group.tool + ' · ' + group.kind), choose, pane);
    choose.onchange = () => {
      const item = items[choose.selectedIndex];
      const links = el('div', null, 'wf-links'), viewer = el('div');
      const activate = index => {
        for (const link of links.children) link.setAttribute('aria-pressed', String(link.value === String(index)));
      };
      const open = index => viewer.replaceChildren(inspect(index, activate));
      pane.replaceChildren();
      if (item.retryCandidate) pane.append(el('p', 'Possible retry · The previous matching call recorded a failure before this request. Intent is unknown.', 'wf-warning'));
      if (item.gap) pane.append(el('p', item.gap, 'wf-warning'));
      for (const [label,index] of [['Request',item.request], ['Result',item.result], ['Following reply',item.reply]]) {
        if (index == null) continue;
        const link = button(label + ' · ' + (index + 1), () => open(index));
        link.value = String(index);
        links.append(link);
      }
      pane.append(links);
      if (item.between && item.between.end > item.between.start) {
        const {start,end} = item.between;
        const within = choices('Intervening events', [(end-start) + (end-start === 1 ? ' intervening event' : ' intervening events'),
          ...events.slice(start,end).map((e,i) => {
            const preview = includeContent && e.captured ? e.content?.slice(0,80) : '';
            return (start+i+1) + ' · ' + e.kind + (preview ? ' · ' + preview : '');
          })]);
        within.onchange = () => {
          if (within.selectedIndex) open(start + within.selectedIndex - 1);
          within.selectedIndex = 0;
        };
        pane.append(within);
      }
      pane.append(viewer);
      open(item.request);
    };
    choose.onchange();
  }

  function showCompaction(marker) {
    const audit = compactionEvidence(events, report, marker);
    const links = el('div'), viewer = el('div');
    const activate = index => {
      for (const link of links.querySelectorAll('button')) link.setAttribute('aria-pressed', String(link.value === String(index)));
    };
    function link(row, label, index) {
      if (index == null) return;
      const node = button(`${label} · ${index + 1}`, () => viewer.replaceChildren(inspect(index, activate)));
      node.value = String(index);
      row.append(node);
    }
    detail.replaceChildren(el('h3', 'Context change'),
      el('p', 'Compare the segments on either side of this marker. The record cannot tell us what context remained or why actions changed.'));
    const choose = choices('Repeated request across compaction', audit.matches.map(({tool,before,after}) =>
      `${tool} · ${before.request + 1} → ${after.request + 1} · ${events[before.request].content.slice(0,80)}`));
    if (audit.matches.length) {
      detail.append(el('h4', `Matching requests across this marker · ${audit.matches.length}`), choose);
    } else if (includeContent) detail.append(el('p', 'No exact match across this marker in the available requests.'));
    detail.append(links, viewer);
    choose.onchange = () => {
      links.replaceChildren();
      const match = audit.matches[choose.selectedIndex];
      for (const side of ['before','after']) {
        const row = el('div', null, 'wf-links');
        row.append(el('strong', side === 'before' ? 'Before' : 'After'));
        const item = match?.[side];
        if (item) {
          link(row, 'Request', item.request);
          if (item.result == null) row.append(el('span', 'Result unavailable'));
          else {
            const late = side === 'before' && item.result > marker ? ' (after marker)' : '';
            link(row, `Result: ${item.outcome}${late}`, item.result);
          }
        }
        link(row, 'User message', audit[side].user);
        link(row, 'Usage', audit[side].usage);
        if (row.children.length === 1) row.append(el('span', 'No user message or usage recorded here.'));
        links.append(row);
        if (side === 'before') {
          const boundary = el('div', null, 'wf-links');
          link(boundary, 'Marker', marker);
          links.append(boundary);
        }
      }
      viewer.replaceChildren(inspect(marker, activate));
    };
    choose.onchange();
  }

  let active;
  function finding(label, subtitle, show) {
    const item = button('', () => {
      active?.setAttribute('aria-pressed','false');
      item.setAttribute('aria-pressed','true');
      active = item;
      show();
      detail.scrollTop = 0;
      if (matchMedia('(max-width: 760px)').matches) detail.focus();
    });
    item.append(el('strong',label), el('span',subtitle));
    list.append(item);
    if (!active) {
      active = item;
      item.setAttribute('aria-pressed','true');
      show();
    }
  }
  list.append(el('h3', 'Repeated requests · ' + (includeContent ? groups.length : 'Unavailable')));
  for (const group of groups) {
    const text = events[group.occurrences[0].request].content;
    finding(group.tool + ' × ' + group.occurrences.length, text.slice(0,100), () => showGroup(group));
  }
  list.append(el('h3', 'Context changes · ' + compactions.length));
  for (const index of compactions) {
    finding('Compaction · ' + (index + 1), events[index].partial_record ? 'Partial header' : 'Recorded boundary', () => showCompaction(index));
  }
  if (!active) detail.append(el('h3', 'No findings in this window'),
    el('p', 'Check History for other requests or unsupported events. A limited read can miss evidence.'));
}

export function createWorkFindings({api, inventory, selected, provenance}) {
  const dialog = el('dialog');
  dialog.id = 'work-findings';
  const header = el('div', null, 'wf-row');
  const heading = el('h2','Repeated work');
  heading.id = 'wf-title';
  dialog.setAttribute('aria-labelledby', heading.id);
  const source = el('div', null, 'wf-source');
  const status = el('p'), newer = el('div', null, 'wf-warning');
  status.setAttribute('role','status');
  newer.hidden = true;
  const content = el('div');
  const run = button('Reload findings', () => controller ? reset('Read cancelled.') : read());
  header.append(heading, run, button('Close', () => dialog.close()));
  dialog.append(header, source, status, newer, content);
  document.body.append(dialog);
  let controller, owner, capture;
  const current = () => inventory()?.sessions.find(s => s.id === selected());
  function reset(message) {
    controller?.abort();
    controller = owner = null;
    content.replaceChildren();
    status.textContent = message;
    newer.hidden = true;
    run.textContent = 'Reload findings';
  }
  function refresh() {
    if (!dialog.open || !owner) return;
    const session = current();
    if (session?.status !== 'watching' || identity(owner) !== identity(session) || capture !== inventory().include_content) {
      reset('Source changed or unavailable. Reload to check the current selection.');
      return;
    }
    if (session.last_activity !== owner.last_activity || session.live_count !== owner.live_count) {
      newer.textContent = 'New activity observed. Reload to include later events.';
      newer.hidden = false;
    }
  }
  async function read() {
    reset('');
    const session = current();
    if (session?.status !== 'watching') {
      source.textContent = '';
      status.textContent = 'Waiting for a readable source. Reload after indexing or reconnecting.';
      return;
    }
    owner = session;
    capture = inventory().include_content;
    controller = new AbortController();
    const {signal} = controller;
    source.textContent = providerName(session.agent) + ' · ' + session.project + ' · ' + (session.session_id || 'ID unavailable');
    run.textContent = 'Cancel read';
    status.textContent = 'Reading unfiltered history…';
    try {
      const history = await loadWorkHistory(api, session, signal, n => { status.textContent = n + ' events loaded…'; }, {usage:true});
      if (signal.aborted || !dialog.open) return;
      refresh();
      if (signal.aborted) return;
      renderFindings(content, history, capture, provenance);
      status.textContent = history.events.length + ' events · Unfiltered history at ' +
        new Date(history.readAt).toLocaleTimeString() + ' · Later activity requires a reload.';
      run.textContent = 'Reload findings';
      controller = null;
    } catch (error) {
      if (!signal.aborted) reset(error instanceof HistoryOwnerError ? error.message :
        'Could not verify an uninterrupted read of this source. Reload findings to try again.');
    }
  }
  dialog.onclose = () => reset('');
  document.getElementById('work-open').onclick = () => {
    dialog.showModal();
    read();
  };
  return {refresh};
}
