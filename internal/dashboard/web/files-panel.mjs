import {fileEdits} from './file-edits.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';

function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

const statusLabel = {success:'Tool succeeded', failure:'Tool failed', unknown:'Unconfirmed'};

function renderChange(change, events, provenance) {
  const section = el('section', null, 'file-change');
  const header = el('div', null, 'file-change-heading');
  const title = change.target ? `Move to ${change.target}` : change.action;
  header.append(el('strong', title), el('span', statusLabel[change.status], 'file-' + change.status));
  section.append(header);
  if (change.action === 'Write') section.append(el('p','Requested contents. Previous contents unavailable.'));
  if (change.action === 'Delete') section.append(el('p','Deletion requested. Previous contents unavailable.'));
  if (change.action === 'Replace all') section.append(el('p','Replacement pattern. The number of matches is unknown.'));
  if (change.lines.length) {
    const pre = el('pre', null, 'file-patch');
    for (const line of change.lines.slice(0, 400)) {
      const kind = change.action === 'Write' ? '' : line[0] === '+' ? 'file-add' : line[0] === '-' ? 'file-remove' : '';
      pre.append(el('span', line + '\n', kind));
    }
    section.append(pre);
    if (change.lines.length > 400) section.append(el('p','Preview limited to 400 lines. See the request below.'));
  }
  const evidence = el('details', null, 'file-evidence');
  evidence.append(el('summary', `Request ${change.request + 1} · ${events[change.request].tool}`));
  // A multi-file patch shares one potentially large payload across paths.
  // Materialize that text only while the reviewer wants the literal record.
  evidence.ontoggle = () => {
    if (!evidence.open) {
      while (evidence.childElementCount > 1) evidence.lastElementChild.remove();
      return;
    }
    for (const index of [change.request, change.result]) {
      if (index == null) {
        evidence.append(el('p',change.gap || 'No confirmed result in this read.'));
        continue;
      }
      const record = events[index];
      evidence.append(el('strong', index === change.request ? 'Request' : 'Result'),
        el('pre', record.captured ? record.content : 'Content unavailable'), provenance(record));
      if (record.clipped) evidence.append(el('p','Truncated in source preview.'));
    }
  };
  section.append(evidence);
  return section;
}

function renderFiles(pane, history, provenance) {
  const {files, skipped, limited, partial} = fileEdits(history, {includeContent:true});
  pane.replaceChildren();
  const warnings = [];
  if (partial) warnings.push('Partial history. Some records may be missing.');
  if (history.limited || limited) warnings.push('Read limit reached. Later edits may be missing.');
  if (skipped) warnings.push(`Skipped ${skipped} incomplete, replayed or unsupported edit request${skipped === 1 ? '' : 's'}.`);
  if (warnings.length) pane.append(el('p', warnings.join(' '), 'file-warning'));
  if (!files.length) {
    pane.append(el('p','No supported edit requests found. Check History for shell commands or other tools.'));
    return;
  }
  const search = el('input');
  search.type = 'search';
  search.placeholder = 'Filter file paths';
  search.setAttribute('aria-label', search.placeholder);
  const count = el('strong');
  const toolbar = el('div', null, 'file-toolbar');
  toolbar.append(count, search);
  const list = el('div', null, 'file-list');
  pane.append(toolbar, list);
  function filter() {
    const term = search.value.toLowerCase();
    const matches = files.filter(f => f.path.toLowerCase().includes(term) ||
      f.changes.some(c => c.target?.toLowerCase().includes(term)));
    count.textContent = `${matches.length} ${matches.length === 1 ? 'path' : 'paths'}`;
    list.replaceChildren();
    if (!matches.length) list.append(el('p','No matching paths. Clear the filter to see all edits.'));
    for (const file of matches) {
      const row = el('details', null, 'file-row');
      const summary = el('summary');
      const title = el('bdi', file.path);
      const totals = el('span', null, 'file-counts');
      for (const [status, label] of [['success','succeeded'],['failure','failed'],['unknown','unconfirmed']]) {
        const n = file.changes.filter(c => c.status === status).length;
        if (n) totals.append(el('span', `${n} ${label}`, 'file-' + status));
      }
      summary.append(title, totals);
      row.append(summary);
      // Render only the open path, in source order. Page repeated edits so a
      // frequently rewritten file cannot expand into an unbounded DOM.
      row.ontoggle = () => {
        while (row.childElementCount > 1) row.lastElementChild.remove();
        if (!row.open) return;
        let cursor = 0;
        const more = el('button','Show more edits','agent-node');
        function showMore() {
          more.remove();
          const end = Math.min(cursor + 10, file.changes.length);
          while (cursor < end) row.append(renderChange(file.changes[cursor++], history.events, provenance));
          if (cursor < file.changes.length) row.append(more);
        }
        more.onclick = showMore;
        showMore();
      };
      list.append(row);
      if (matches.length === 1) row.open = true;
    }
  }
  search.oninput = filter;
  filter();
}

export function createFilesPanel({api, pane, provenance}) {
  let controller, identity;
  function clear() {
    if (!identity) return;
    controller?.abort();
    controller = identity = null;
    pane.replaceChildren();
  }
  async function show(source, includeContent) {
    const key = JSON.stringify([source?.id, source?.path, source?.session_id, source?.agent,
      source?.reader_id, source?.generation, source?.status, includeContent]);
    if (identity === key) return;
    clear();
    identity = key;
    if (!source || source.status !== 'watching' || !source.session_id) {
      pane.textContent = 'Source unavailable. Select an active transcript.';
      return;
    }
    if (includeContent !== true) {
      pane.textContent = 'File paths and patches are private. Start AgentView with --include-content to review edit requests.';
      return;
    }
    if (!['codex','claude'].includes(source.agent) || source.capture_mode !== 'file_observation') {
      pane.textContent = 'Files & Diffs supports Claude Code and Codex transcripts.';
      return;
    }
    controller = new AbortController();
    const {signal} = controller;
    const progress = el('span','Reading edit requests…');
    const cancel = el('button','Cancel read','agent-node');
    cancel.onclick = () => {
      controller?.abort();
      pane.textContent = 'Read cancelled. Refresh to retry.';
    };
    pane.append(progress, cancel);
    try {
      const history = await loadWorkHistory(api, source, signal, n => {
        progress.textContent = `Read ${n} events…`;
      });
      if (!signal.aborted) renderFiles(pane, {...history, session:source}, provenance);
    } catch (error) {
      if (!signal.aborted) pane.textContent = error instanceof HistoryOwnerError ? error.message :
        'Could not read a consistent history. Refresh to retry.';
    }
  }
  return {show, clear};
}
