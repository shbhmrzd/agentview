// Files & diffs extraction + structured tool card formatting for the cockpit UI.

const EDIT_TOOLS = new Set(['Edit', 'Write', 'MultiEdit', 'NotebookEdit', 'apply_patch']);
const SHELL_TOOLS = new Set(['Bash', 'exec_command', 'shell', 'local_shell']);

function toolBase(name) {
  if (!name) return '';
  const idx = name.lastIndexOf('.');
  return idx >= 0 ? name.slice(idx + 1) : name;
}

function parseJSON(text) {
  if (typeof text !== 'string') return null;
  try { return JSON.parse(text); } catch { return null; }
}

function resolvePath(base, file) {
  if (!file) return '';
  if (file.startsWith('/') || !base) return file;
  return base.replace(/\/+$/, '') + '/' + file.replace(/^\.\//, '');
}

function shortPath(file, base) {
  if (!file) return '';
  if (base) {
    const prefix = base.replace(/\/+$/, '') + '/';
    if (file.startsWith(prefix)) return file.slice(prefix.length);
  }
  return file;
}

function shellQuote(value) {
  if (/^[A-Za-z0-9_./:@%+=,-]+$/.test(value)) return value;
  return `'${String(value).replace(/'/g, `'\\''`)}'`;
}

// Build a copy-ready CLI resume command for supported providers.
export function resumeCommand(session) {
  if (!session?.session_id) return '';
  const id = session.session_id;
  const cd = session.directory ? `cd ${shellQuote(session.directory)} && ` : '';
  if (session.agent === 'claude') return `${cd}claude --resume ${shellQuote(id)}`;
  if (session.agent === 'codex') return `${cd}codex resume ${shellQuote(id)}`;
  return '';
}

// Parse Codex apply_patch input into per-file hunks.
export function parseApplyPatch(raw, workdir = '') {
  let text = raw;
  const parsed = parseJSON(raw);
  if (parsed && typeof parsed === 'object') {
    text = parsed.input || parsed.patch || '';
  }
  if (typeof text !== 'string' || !text.trim()) return [];
  const entries = [];
  let current = null;
  for (const rawLine of text.replace(/\r\n/g, '\n').split('\n')) {
    if (rawLine === '*** Begin Patch' || rawLine === '*** End Patch') continue;
    const add = rawLine.match(/^\*\*\* Add File: (.+)$/);
    const upd = rawLine.match(/^\*\*\* Update File: (.+)$/);
    const del = rawLine.match(/^\*\*\* Delete File: (.+)$/);
    const mov = rawLine.match(/^\*\*\* Move to: (.+)$/);
    if (add || upd || del) {
      if (current) entries.push(current);
      const op = add ? 'added' : del ? 'deleted' : 'updated';
      const target = (add || upd || del)[1].trim();
      current = {
        path: resolvePath(workdir, target),
        displayPath: shortPath(resolvePath(workdir, target), workdir) || target,
        op,
        lines: [],
      };
      continue;
    }
    if (mov && current) {
      const target = mov[1].trim();
      current.movedFrom = current.displayPath;
      current.path = resolvePath(workdir, target);
      current.displayPath = shortPath(current.path, workdir) || target;
      continue;
    }
    if (current) current.lines.push(rawLine);
  }
  if (current) entries.push(current);
  return entries;
}

function buildReplacementLines(oldText, newText) {
  const lines = [];
  if (typeof oldText === 'string' && oldText.length) {
    for (const line of oldText.replace(/\r\n/g, '\n').split('\n')) lines.push('-' + line);
  }
  if (typeof newText === 'string' && newText.length) {
    for (const line of newText.replace(/\r\n/g, '\n').split('\n')) lines.push('+' + line);
  }
  return lines;
}

// Extract recorded edit operations from a tool.requested event.
export function extractEditsFromEvent(e, workdir = '') {
  if (!e || e.kind !== 'tool.requested' || !e.captured) return [];
  const tool = toolBase(e.tool);
  if (!EDIT_TOOLS.has(tool)) return [];
  const dir = e.working_directory || workdir;
  if (tool === 'apply_patch') {
    return parseApplyPatch(e.content, dir).map(item => ({
      ...item,
      tool,
      callId: e.call_id || '',
      event: e,
    }));
  }
  const args = parseJSON(e.content);
  if (!args || typeof args !== 'object') return [];
  if (tool === 'Edit') {
    const file = args.file_path || '';
    if (!file) return [];
    const abs = resolvePath(dir, file);
    return [{
      path: abs,
      displayPath: shortPath(abs, workdir) || file,
      op: 'updated',
      tool,
      callId: e.call_id || '',
      lines: buildReplacementLines(args.old_string, args.new_string),
      event: e,
    }];
  }
  if (tool === 'MultiEdit') {
    const file = args.file_path || '';
    if (!file) return [];
    const abs = resolvePath(dir, file);
    const lines = [];
    const edits = Array.isArray(args.edits) ? args.edits : [];
    edits.forEach((part, idx) => {
      if (idx > 0) lines.push('@@ edit ' + (idx + 1) + ' @@');
      lines.push(...buildReplacementLines(part?.old_string, part?.new_string));
    });
    return [{
      path: abs,
      displayPath: shortPath(abs, workdir) || file,
      op: 'updated',
      tool,
      callId: e.call_id || '',
      lines,
      event: e,
    }];
  }
  if (tool === 'Write') {
    const file = args.file_path || '';
    if (!file) return [];
    const abs = resolvePath(dir, file);
    const content = typeof args.content === 'string' ? args.content : '';
    const rawLines = content.replace(/\r\n/g, '\n').split('\n');
    const preview = rawLines.slice(0, 120).map(l => '+' + l);
    if (rawLines.length > 120) preview.push(`@@ … ${rawLines.length - 120} more lines omitted @@`);
    return [{
      path: abs,
      displayPath: shortPath(abs, workdir) || file,
      op: 'written',
      tool,
      callId: e.call_id || '',
      lines: preview,
      event: e,
    }];
  }
  if (tool === 'NotebookEdit') {
    const file = args.notebook_path || args.file_path || '';
    if (!file) return [];
    const abs = resolvePath(dir, file);
    const lines = buildReplacementLines('', typeof args.new_source === 'string' ? args.new_source : '');
    return [{
      path: abs,
      displayPath: shortPath(abs, workdir) || file,
      op: 'updated',
      tool,
      callId: e.call_id || '',
      lines,
      event: e,
    }];
  }
  return [];
}

// Group all recorded file edits in source order, attaching paired tool results.
export function extractEditedFiles(events = [], workdir = '') {
  const resultsByCall = new Map();
  for (const e of events) {
    if (e.kind === 'tool.result' && e.call_id) {
      if (!resultsByCall.has(e.call_id)) resultsByCall.set(e.call_id, e);
    }
  }
  const byPath = new Map();
  let totalEdits = 0;
  for (const [index, e] of events.entries()) {
    const ops = extractEditsFromEvent(e, workdir);
    for (const op of ops) {
      totalEdits++;
      const res = op.callId ? resultsByCall.get(op.callId) : null;
      let status = 'unknown';
      if (res) {
        if (res.error || res.outcome?.status === 'failure') status = 'failed';
        else if (res.outcome?.status === 'success' || res.error === false) status = 'succeeded';
      }
      const entry = {
        ...op,
        index,
        status,
        result: res || null,
      };
      if (!byPath.has(op.path)) {
        byPath.set(op.path, {
          path: op.path,
          displayPath: op.displayPath,
          lastOp: op.op,
          edits: [],
          succeeded: 0,
          failed: 0,
          unknown: 0,
        });
      }
      const group = byPath.get(op.path);
      group.edits.push(entry);
      group.lastOp = op.op;
      group[status]++;
    }
  }
  const files = [...byPath.values()].sort((a, b) =>
    b.edits.at(-1).index - a.edits.at(-1).index
  );
  return {files, totalEdits};
}

// Extract structured presentation for a shell or edit tool request.
export function formatToolRequest(e) {
  if (!e?.captured) return null;
  const tool = toolBase(e.tool);
  if (SHELL_TOOLS.has(tool)) {
    const args = parseJSON(e.content);
    if (!args || typeof args !== 'object') return null;
    let cmd = args.command ?? args.cmd;
    if (Array.isArray(cmd)) cmd = cmd.join(' ');
    if (typeof cmd !== 'string' || !cmd.trim()) return null;
    const singleLine = cmd.trim().replace(/\s+/g, ' ');
    return {
      kind: 'shell',
      summaryHint: singleLine.length > 96 ? singleLine.slice(0, 95) + '…' : singleLine,
      command: cmd,
      workdir: typeof args.workdir === 'string' ? args.workdir : '',
      raw: e.content,
    };
  }
  if (EDIT_TOOLS.has(tool)) {
    const edits = extractEditsFromEvent(e, e.working_directory || '');
    if (!edits.length) return null;
    const names = [...new Set(edits.map(item => item.displayPath))];
    const hint = names.length === 1 ? names[0] : `${names[0]} (+${names.length - 1} more)`;
    return {
      kind: 'edit',
      summaryHint: hint,
      edits,
      raw: e.content,
    };
  }
  return null;
}

// Extract clean multi-line output & metadata for a tool.result event.
export function formatToolResult(e) {
  if (!e?.captured || typeof e.content !== 'string') return null;
  const parsed = parseJSON(e.content);
  let output = null;
  let exitCode = e.outcome?.exit_code ?? null;
  let wallSeconds = null;
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
    if (typeof parsed.output === 'string') output = parsed.output;
    if (exitCode == null && typeof parsed.exit_code === 'number') exitCode = parsed.exit_code;
    if (typeof parsed.metadata?.exit_code === 'number' && exitCode == null) exitCode = parsed.metadata.exit_code;
    if (typeof parsed.wall_time_seconds === 'number') wallSeconds = parsed.wall_time_seconds;
    if (typeof parsed.metadata?.duration_seconds === 'number' && wallSeconds == null) wallSeconds = parsed.metadata.duration_seconds;
  } else if (Array.isArray(parsed) && parsed.length && parsed.every(x => x && typeof x.text === 'string')) {
    output = parsed.map(x => x.text).join('\n\n');
  }
  if (output == null) {
    // Plain text result (e.g. Claude Bash output or Codex textual Process exited envelope).
    output = e.content;
  }
  const hasFailureLine = /(?:^|\n)[ \t]*(?:FAIL(?:\s|$)|--- FAIL:|FAILED\b|error\[|npm ERR!|ELIFECYCLE)/.test(output);
  return {
    output,
    exitCode,
    wallSeconds,
    hasFailureLine,
    isStructuredJSON: parsed !== null && typeof parsed === 'object',
    raw: e.content,
  };
}

// Render diff lines with semantic classes into a <pre class="diff-block">.
export function renderDiffBlock(lines = []) {
  const pre = document.createElement('pre');
  pre.className = 'diff-block';
  for (const line of lines) {
    const span = document.createElement('span');
    if (line.startsWith('+') && !line.startsWith('+++')) span.className = 'diff-line diff-add';
    else if (line.startsWith('-') && !line.startsWith('---')) span.className = 'diff-line diff-del';
    else if (line.startsWith('@@')) span.className = 'diff-line diff-hunk';
    else span.className = 'diff-line diff-ctx';
    span.textContent = line + '\n';
    pre.append(span);
  }
  return pre;
}

// Render multi-line output highlighting FAIL / error lines cleanly.
export function renderOutputBlock(text) {
  const pre = document.createElement('pre');
  pre.className = 'tool-output';
  const lines = String(text ?? '').split('\n');
  const highlightRe = /^[ \t]*(?:FAIL(?:\s|$)|--- FAIL:|FAILED\b|error\[|npm ERR!|ELIFECYCLE)/;
  for (const [i, line] of lines.entries()) {
    const suffix = i < lines.length - 1 ? '\n' : '';
    if (highlightRe.test(line)) {
      const mark = document.createElement('span');
      mark.className = 'output-fail-line';
      mark.textContent = line + suffix;
      pre.append(mark);
    } else {
      pre.append(document.createTextNode(line + suffix));
    }
  }
  return pre;
}

// Render the Files tab into the timeline container.
export function renderFilesView(pane, state, {onJumpToCall, provenance}) {
  const el = (tag, cls, text) => {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  };
  if (state.loading) {
    pane.append(el('p', 'muted', state.progress || 'Scanning session for edited files…'));
    return;
  }
  if (state.error) {
    const warn = el('p', 'tree-caution', state.error);
    warn.setAttribute('role', 'alert');
    pane.append(warn);
    return;
  }
  if (state.noContent) {
    pane.append(
      el('h3', '', 'Edited files require captured tool payloads'),
      el('p', 'muted', 'Restart AgentView with --include-content (or use Reveal session content in the macOS app) to inspect file edits and diffs.')
    );
    return;
  }
  const {files, totalEdits} = state.result || {files: [], totalEdits: 0};
  if (!files.length) {
    pane.append(
      el('h3', '', 'No recorded file edits'),
      el('p', 'muted', 'No supported edit tool calls (Edit, Write, MultiEdit, NotebookEdit, apply_patch) were found in this source. Shell commands that modify files stay visible in History.')
    );
    return;
  }
  const summary = el('div', 'files-summary');
  summary.append(
    el('strong', '', `${files.length} ${files.length === 1 ? 'file' : 'files'} touched`),
    el('span', 'muted', `${totalEdits} ${totalEdits === 1 ? 'edit call' : 'edit calls'} recorded${state.limited ? ' · read limit reached' : ''}`)
  );
  pane.append(summary);

  for (const file of files) {
    const card = el('details', 'file-card');
    card.dataset.key = 'file:' + file.path;
    card.open = files.length <= 5;
    const header = el('summary', 'file-card-head');
    const opLabel = {added: 'Added', deleted: 'Deleted', written: 'Written', updated: 'Updated'}[file.lastOp] || 'Edited';
    header.append(
      el('span', `file-op file-op-${file.lastOp}`, opLabel),
      el('span', 'file-path', file.displayPath),
      el('span', 'file-meta', `${file.edits.length} ${file.edits.length === 1 ? 'edit' : 'edits'}`),
    );
    if (file.failed) header.append(el('span', 'pill pill-fail', `${file.failed} failed`));
    else if (file.succeeded === file.edits.length) header.append(el('span', 'pill pill-ok', 'ok'));
    card.append(header);

    const body = el('div', 'file-card-body');
    for (const [idx, edit] of file.edits.entries()) {
      const step = el('div', 'file-edit-step');
      const bar = el('div', 'file-edit-bar');
      bar.append(
        el('strong', '', `#${idx + 1} · ${edit.tool}`),
        el('span', `pill pill-${edit.status === 'succeeded' ? 'ok' : edit.status === 'failed' ? 'fail' : 'muted'}`,
          edit.status === 'succeeded' ? 'succeeded' : edit.status === 'failed' ? 'failed' : 'outcome unknown'),
      );
      if (edit.movedFrom) bar.append(el('span', 'muted', `moved from ${edit.movedFrom}`));
      if (edit.callId && onJumpToCall) {
        const jump = el('button', 'agent-node', 'View in History →');
        jump.type = 'button';
        jump.onclick = () => onJumpToCall(edit.callId);
        bar.append(jump);
      }
      step.append(bar);
      if (edit.lines.length) step.append(renderDiffBlock(edit.lines));
      else step.append(el('p', 'muted', 'No diff preview lines captured.'));
      if (provenance) step.append(provenance(edit.event));
      body.append(step);
    }
    card.append(body);
    pane.append(card);
  }
}
