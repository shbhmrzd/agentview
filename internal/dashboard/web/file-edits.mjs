import {recordedChecks} from './check-evidence.mjs';

// Paths are untrusted transcript labels, never filesystem references. Do not
// resolve, case-fold or merge aliases: two working directories may differ.
function pathLabel(value) {
  return typeof value === 'string' && value.length <= 4096 && value.trim() &&
    !/[\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]/.test(value);
}

function inputObject(text) {
  try {
    const input = JSON.parse(text);
    // A duplicate field must not silently redirect an edit to the last path.
    const keys = new Set();
    for (const [,quoted] of text.matchAll(/("(?:[^"\\]|\\.)*")\s*:/g)) {
      const key = JSON.parse(quoted);
      if (keys.has(key)) return;
      keys.add(key);
    }
    if (input && typeof input === 'object' && !Array.isArray(input)) return input;
  } catch { /* Unsupported or incomplete input. */ }
}

function claudeEdit({tool, content}) {
  const input = inputObject(content);
  if (!pathLabel(input?.file_path)) return;
  const path = input.file_path;
  if (tool === 'Write' && typeof input.content === 'string') {
    // Write may replace a file. It supplies no old contents for a comparison.
    return [{path, action:'Write', lines:input.content.split(/\r?\n/)}];
  }
  if (tool !== 'Edit' || typeof input.old_string !== 'string' || typeof input.new_string !== 'string') return;
  const prefixed = (text, prefix) => text ? text.replace(/\r?\n$/, '').split(/\r?\n/).map(line => prefix + line) : [];
  return [{path, action:input.replace_all === true ? 'Replace all' : 'Edit',
    lines:[...prefixed(input.old_string, '-'), ...prefixed(input.new_string, '+')]}];
}

function codexPatch({content, native_type}) {
  if (native_type === 'response_item:function_call') {
    const args = inputObject(content);
    if (!args || ('input' in args && 'patch' in args)) return;
    content = args.input ?? args.patch;
  }
  if (typeof content !== 'string') return;
  const lines = content.trimEnd().split(/\r?\n/);
  if (lines.shift() !== '*** Begin Patch' || lines.pop() !== '*** End Patch') return;
  const changes = [];
  let current;
  for (const line of lines) {
    const header = /^\*\*\* (Update|Add|Delete) File: (.+)$/.exec(line);
    if (header) {
      if (!pathLabel(header[2])) return;
      current = {path:header[2], action:header[1], lines:[]};
      changes.push(current);
    } else if (!current || current.action === 'Delete') {
      return;
    } else if (line.startsWith('*** Move to: ')) {
      const target = line.slice('*** Move to: '.length);
      if (current.action !== 'Update' || current.lines.length || !pathLabel(target)) return;
      current.action = 'Move';
      current.target = target;
    } else if (line.startsWith('+') || (current.action !== 'Add' &&
        (/^(?:-| |@@)/.test(line) || line === '*** End of File'))) {
      current.lines.push(line);
    } else return;
  }
  if (!changes.length || changes.some(c => ['Add','Update'].includes(c.action) &&
      !c.lines.some(line => /^[+-]/.test(line)))) return;
  return changes;
}

// Reuse verification's single-reader, native call/result matching. A tool
// success is evidence about the request, not about the current checkout.
export function fileEdits(history, {includeContent = false} = {}) {
  const report = {files:[], skipped:0, limited:false, partial:!!history.partial};
  if (includeContent !== true) return report;
  const {session, events} = history;
  const {edits} = recordedChecks(history, {includeContent});
  const codex = session.agent === 'codex';
  const names = codex ? ['apply_patch','functions.apply_patch'] : ['Edit','Write'];
  const files = new Map();
  let remaining = 2 * 1024 * 1024, operations = 500;
  report.skipped = events.filter(e => e.kind === 'tool.requested' && names.includes(e.tool)).length - edits.length;
  for (const edit of edits) {
    const request = events[edit.request];
    remaining -= request.content.length;
    if (remaining < 0) { report.limited = true; break; }
    const changes = codex ? codexPatch(request) : claudeEdit(request);
    if (!changes) { report.skipped++; continue; }
    operations -= changes.length;
    if (operations < 0) { report.limited = true; break; }
    for (const change of changes) {
      if (!files.has(change.path)) files.set(change.path, {path:change.path, changes:[]});
      files.get(change.path).changes.push({...change, ...edit, status:edit.outcome?.status || 'unknown'});
    }
  }
  report.files = [...files.values()];
  return report;
}
