import {jvmCommand, jvmSummary} from './jvm-checks.mjs';
import {npmCommand, npmSummary} from './npm-checks.mjs';
import {pytestCommand, pytestSummary} from './pytest-checks.mjs';
import {recordedContext, requestEvidence} from './repeated-work.mjs';

// Accept a small literal subset. In particular, parsing a JSON object alone
// would silently select the last of two conflicting command fields.
function object(text) {
  try {
    const value = JSON.parse(text);
    if (!value || Array.isArray(value) || typeof value !== 'object') return;
    const compact = text.replace(/"(?:[^"\\]|\\.)*"|\s+/g, part => part[0] === '"' ? part : '');
    if (JSON.stringify(value) === compact) return value;
  } catch { /* Unsupported envelope. */ }
}

export function shellInput(event, codex) {
  const args = object(event.content);
  const keys = codex ? ['cmd','workdir','yield_time_ms','max_output_tokens'] : ['command','description','timeout'];
  if (!args || Object.keys(args).some(k => !keys.includes(k))) return;
  for (const key of ['yield_time_ms','max_output_tokens','timeout']) {
    if (key in args && (!Number.isSafeInteger(args[key]) || args[key] < 0)) return;
  }
  if ('description' in args && typeof args.description !== 'string') return;
  const command = args[keys[0]];
  if (typeof command !== 'string' || command.length > 512 || /[^\x20-\x7e]/.test(command)) return;
  if (args.workdir !== undefined && (typeof args.workdir !== 'string' ||
      !/^\/[a-zA-Z0-9._/-]{0,511}$/.test(args.workdir))) return;
  return {command, directory:args.workdir || null};
}

function testCommand(event, codex) {
  const input = shellInput(event,codex);
  if (!input) return;
  const {command} = input;
  const spec = goCommand(command) || pytestCommand(command) || npmCommand(command) || jvmCommand(command);
  if (spec) return {...spec, ...input};
}

function goCommand(command) {
  const [go,test,...tokens] = command.split(' ');
  if (go !== 'go' || test !== 'test') return;
  let run;
  if (tokens[0] === '-run') {
    tokens.shift();
    run = tokens.shift();
    if (!run || !/^[A-Za-z][A-Za-z0-9_]*$/.test(run)) return;
  }
  const target = tokens.shift() ?? '.';
  if (tokens.length || (target !== '.' && target !== './...' &&
      !/^\.\/[a-zA-Z0-9_][a-zA-Z0-9_-]*(?:\/[a-zA-Z0-9_][a-zA-Z0-9_-]*)*(?:\/\.\.\.)?$/.test(target))) return;
  return {runner:'Go', target, run};
}

// The observer establishes the native outcome. Never extract an exit from
// command output or treat a running process as a completed check.
export function processOutput(text, code) {
  if (!Number.isSafeInteger(code)) return;
  const data = object(text);
  if (data) {
    if (typeof data.output === 'string' && data.exit_code === code && !('session_id' in data)) return data.output;
    return;
  }
  const rows = text.split(/\r?\n/);
  const marker = rows.findIndex(row => row === 'Output:' || row === 'Final output:');
  if (marker < 1 || marker > 4) return;
  const seen = new Set();
  let matched = false;
  for (const row of rows.slice(0,marker)) {
    const exit = /^(?:Process exited with code |Exit code: ?|Exit code )(-?\d+)$/.exec(row);
    if (exit) {
      if (matched || Number(exit[1]) !== code) return;
      matched = true;
    } else {
      if (!/^(?:Chunk ID: [\w-]+|Wall time: \d+(?:\.\d+)? seconds?|Original token count: \d+)$/.test(row)) return;
      const key = row.split(':')[0];
      if (seen.has(key)) return;
      seen.add(key);
    }
  }
  if (!matched) return;
  const output = rows.slice(marker+1).join('\n');
  if (/^(?:Final output:|Output:|Process (?:exited with code|running with session)|Exit code[: ])/m.test(output)) return;
  return output;
}

function testSummary(event, codex, command) {
  if (event.captured !== true || event.clipped || typeof event.content !== 'string' ||
      event.content.length > 65536) return null;
  let text = event.content;
  if (codex) {
    text = processOutput(text, event.outcome?.exit_code);
    if (text == null) return null;
  }
  if (/^(?:Warning: truncated output|[^\n]{0,12}Output truncated\b)|…\d+ tokens truncated…/m.test(text)) return null;
  if (command.runner === 'pytest') return pytestSummary(text);
  if (command.runner === 'npm') return npmSummary(text);
  if (command.runner === 'Maven' || command.runner === 'Gradle') return jvmSummary(text, command.runner, command.target);
  if (command.runner !== 'Go') return null;
  const lines = {ok:0, cached:0, noFiles:0, noTests:0, failed:0};
  for (const line of text.split(/\r?\n/)) {
    if (/^\?[ \t]+\S+[ \t]+\[no test files\]$/.test(line)) lines.noFiles++;
    else if (/^ok[ \t]+\S+[ \t]+(?:[0-9]+\.[0-9]+s|\(cached\))[ \t]+\[no tests to run\]$/.test(line)) lines.noTests++;
    else if (/^ok[ \t]+\S+[ \t]+\(cached\)$/.test(line)) lines.cached++;
    else if (/^ok[ \t]+\S+[ \t]+[0-9]+\.[0-9]+s$/.test(line)) lines.ok++;
    else if (/^FAIL[ \t]+\S+[ \t]+[0-9]+\.[0-9]+s$/.test(line)) lines.failed++;
  }
  // A bare FAIL, setup/build failure or test-level failure can coexist
  // with successful package lines. Keep this separate from package counts.
  return {lines, failureMarker:/^(?:FAIL(?:\s|$)|--- FAIL:)/m.test(text)};
}

export function nativeOutcome(result) {
  const {status,basis,exit_code:code} = result?.outcome || {};
  if (!result || !['success','failure'].includes(status) || (result.error && status !== 'failure')) return;
  if (basis === 'recorded_process_exit; not overall task outcome' && Number.isSafeInteger(code) &&
      (code === 0) === (status === 'success')) return {status, basis:'Process exit ' + code};
  if (basis === 'native_is_error' && code == null) return {status, basis:'Native is_error=' + (status === 'failure')};
}

function ordered(events, path) {
  const first = events[0]?.source;
  if (!path || !first?.reader_id || !Number.isSafeInteger(first.generation) || first.generation < 1) return false;
  const ids = new Set();
  let last = -1;
  for (const {source,id} of events) {
    if (!id || ids.has(id) || source?.path !== path || source.kind !== 'jsonl' ||
        source.reader_id !== first.reader_id || source.generation !== first.generation ||
        !Number.isSafeInteger(source.offset) || source.offset < last || source.offset < 0) return false;
    ids.add(id);
    last = source.offset;
  }
  return true;
}

// A recorded context can rule out a match, but isn't a workdir argument.
// Isolate conflicting request/result hints even from other conflicts.
export function checkScope(check) {
  const context = check.directory ? '' : check.contextDirectory;
  return JSON.stringify([check.command, check.directory, check.contextDirectory === null ? check.request : context]);
}

export function compatibleEdit(check, edit) {
  if (check.contextDirectory === null || edit.contextDirectory === null) return false;
  if (check.directory) return !edit.contextDirectory || check.directory === edit.contextDirectory;
  return check.contextDirectory === edit.contextDirectory;
}

// Entries are offsets into this frozen read only. Never order different pins,
// infer an edit from shell text, or promote a requested directory to an ID.
export function recordedChecks({session, events, partial}, {includeContent = false, evidence} = {}) {
  const report = {checks:[], edits:[], gaps:[], skipped:0};
  const {checks, edits, gaps} = report;
  if (includeContent !== true) gaps.push('Checks need --include-content.');
  else if (!['codex','claude'].includes(session.agent) || session.capture_mode !== 'file_observation')
    gaps.push('Checks support Claude Code and Codex file history.');
  else if (!events.length || events.length > 10000 || !ordered(events,session.path))
    gaps.push('Checks need an ordered read of one source.');
  if (gaps.length) return report;
  const codex = session.agent === 'codex';
  evidence ??= requestEvidence(events);
  const counts = new Map();
  events.forEach((e,request) => {
    if (e.kind !== 'tool.requested' || e.inherited || e.checkpoint_replay) return;
    const shell = codex ? ['exec_command','functions.exec_command'].includes(e.tool) : e.tool === 'Bash';
    const edit = codex ? ['apply_patch','functions.apply_patch'].includes(e.tool) : ['Edit','Write'].includes(e.tool);
    if (!shell && !edit) return;
    const native = codex ? e.native_type === 'response_item:function_call' ||
      (edit && e.native_type === 'response_item:custom_tool_call') : e.native_type === 'assistant';
    if (!native || e.captured !== true || e.clipped || e.partial_record ||
        typeof e.content !== 'string' || !e.content || (shell && e.content.length > 4096)) {
      if (shell) report.lastUnreadableShell = request;
      report.skipped++;
      return;
    }
    const command = shell && testCommand(e,codex);
    if (!edit && !command) { report.skipped++; return; }
    const pair = evidence(request);
    const r = events[pair.result];
    const expected = codex ? e.native_type + '_output' : 'user';
    const result = r && e.correlation_status === 'pending' && !r.inherited && !r.checkpoint_replay && r.native_type === expected &&
      r.tool === e.tool && r.source.offset > e.source.offset ? pair.result : null;
    const outcome = nativeOutcome(events[result]);
    const gap = pair.result == null ? pair.gap : 'Result identity or source position unavailable.';
    const item = {request, result, outcome, gap:result == null ? gap : '',
      contextDirectory:recordedContext(e, events[result]),
      start:e.source.offset, end:outcome ? r.source.offset : Infinity};
    if (edit) { edits.push(item); return; }
    const key = checkScope({...item, ...command});
    const attempt = (counts.get(key) || 0) + 1;
    counts.set(key,attempt);
    const summary = result == null ? null : testSummary(r,codex,command);
    checks.push({...item, ...command, attempt, lines:summary?.lines ?? null,
      failureMarker:summary?.failureMarker ?? false});
  });

  if (typeof session.session_id !== 'string' || !session.session_id.trim() || session.status !== 'watching')
    gaps.push('Session identity unavailable.');
  if (partial || events.some(e => e.partial_record || e.inherited || e.checkpoint_replay))
    gaps.push('History is partial or includes replayed events.');
  if (gaps.length) return report;

  // Sweep once. A prior edit can still be open when another one finishes.
  // Multiple blocks in the same JSONL record have no strict order here.
  let cursor = 0, previous;
  for (const check of checks) {
    while (cursor < edits.length && edits[cursor].start <= check.start) {
      const edit = edits[cursor++];
      if (!previous || previous.end < edit.end) previous = edit;
    }
    if (!check.outcome) continue;
    const next = edits[cursor];
    if (previous?.end >= check.start) check.overlap = previous;
    else if (next?.start <= check.end) check.overlap = next;
    else {
      check.before = previous;
      check.after = next;
      check.ordered = true;
    }
  }
  // Link only a later request in the same scope after the edit returned.
  const later = new Map();
  for (let i = checks.length - 1; i >= 0; i--) {
    const check = checks[i], key = checkScope(check), next = later.get(key);
    if (check.after && next?.ordered && next.start > check.after.end && compatibleEdit(next, check.after)) {
      check.repeat = next.request;
    }
    later.set(key,check);
  }
  return report;
}

export {object as literalObject};
