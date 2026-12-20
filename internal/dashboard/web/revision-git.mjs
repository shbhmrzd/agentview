import {literalObject, nativeOutcome, processOutput, shellInput} from './check-evidence.mjs';

// A recorded Git status describes one instant. Even two matching observations
// cannot identify the bytes in an ignored file or exclude unobserved changes.
function statusCommand(command) {
  const tokens = command.split(' ');
  if (tokens.shift() !== 'git') return false;
  if (tokens[0] === '--no-optional-locks') tokens.shift();
  if (tokens.shift() !== 'status') return false;
  const flags = new Set(tokens);
  return flags.size === 4 && tokens.length === 4 && flags.has('--porcelain=v2') &&
    (flags.has('--branch') || flags.has('-b')) && (flags.has('--untracked-files=all') || flags.has('-uall')) &&
    flags.has('--ignore-submodules=none');
}

function parseStatus(text) {
  if (!text || text.length > 65536 || /[\x00-\x08\x0b\x0c\x0e-\x1f]/.test(text)) return;
  const rows = text.replace(/\r?\n$/, '').split(/\r?\n/);
  const oid = /^# branch\.oid ([0-9a-f]{40}|[0-9a-f]{64})$/.exec(rows.shift())?.[1];
  if (!oid || /^0+$/.test(oid) || !/^# branch\.head \S+$/.test(rows.shift())) return;
  if (rows[0]?.startsWith('# branch.upstream ')) {
    if (!/^# branch\.upstream \S+$/.test(rows.shift())) return;
    if (/^# branch\.ab \+(?:\d+|\?) -(?:\d+|\?)$/.test(rows[0])) rows.shift();
  }
  // Unknown or truncated rows are insufficient even for a dirty observation.
  const hash = '[0-9a-f]{' + oid.length + '} ';
  const prefix = ' [A-Z.]{2} (?:N\\.\\.\\.|S[.C][.M][.U]) ';
  const mode = '[0-7]{6} ';
  const entry = new RegExp('^(?:\\? .+|[12]' + prefix + mode.repeat(3) + hash.repeat(2) +
    '.+|u' + prefix + mode.repeat(4) + hash.repeat(3) + '.+)$');
  if (rows.some(line => !entry.test(line))) return;
  return {oid, dirty:rows.length > 0};
}

// A session directory is mutable. Use only the context of the original
// request or its explicit argument and keep comparisons local to that source.
export function checkDirectory(history, item) {
  const request = history.events[item.request], result = history.events[item.result];
  if (request.context_cwd && result?.context_cwd && request.context_cwd !== result.context_cwd) return null;
  const dir = item.directory || request.context_cwd;
  return typeof dir === 'string' && dir.length <= 512 && dir.startsWith('/') &&
    !/[\x00-\x1f\x7f]|\/\/|\/\.{1,2}(?:\/|$)/.test(dir) ? dir : null;
}

// Extra fields can carry conflicting exit codes or explicit truncation.
const outputKeys = new Set(['exit_code','output','chunk_id','wall_time_seconds','original_token_count']);
export function completeOutput(result, codex) {
  if (result?.captured !== true || result.clipped || typeof result.content !== 'string' ||
      result.content.length > 65536) return;
  if (!codex) return result.content;
  const data = literalObject(result.content);
  if (data && Object.keys(data).some(key => !outputKeys.has(key))) return;
  return processOutput(result.content,result.outcome?.exit_code);
}

function observation(history, request, evidence) {
  const {events, session} = history;
  const codex = session.agent === 'codex';
  const e = events[request];
  if (e.captured !== true || e.clipped || typeof e.content !== 'string' || !e.content || e.content.length > 4096 || e.correlation_status !== 'pending') return;
  if (codex ? !['exec_command','functions.exec_command'].includes(e.tool) ||
      e.native_type !== 'response_item:function_call' : e.tool !== 'Bash' || e.native_type !== 'assistant') return;
  const input = shellInput(e, codex);
  if (!input || !statusCommand(input.command)) return;
  const {result} = evidence(request);
  const r = events[result];
  if (!r || r.tool !== e.tool ||
      r.source.offset <= e.source.offset || nativeOutcome(r)?.status !== 'success' ||
      r.native_type !== (codex ? 'response_item:function_call_output' : 'user')) return;
  if (codex ? r.outcome.exit_code !== 0 : r.outcome.basis !== 'native_is_error') return;
  const status = parseStatus(completeOutput(r,codex));
  const dir = checkDirectory(history, {...input, request, result});
  if (!status || !dir) return;
  return {...status,dir,request,result,start:e.source.offset,end:r.source.offset};
}

// Work only on a validated complete read. Require three consecutive, paired
// tools in strict source order, with no other invocation spanning the run.
export function gitEvidence(history, report, evidence, {includeContent = false} = {}) {
  const observations = [], brackets = new Map();
  if (includeContent !== true || history.partial || history.owner_conflict || history.omitted ||
      history.diagnostics || history.limited || report.gaps.length) return {observations, brackets};
  const {events} = history, tools = [], status = new Map();
  let openUntil = -1;
  events.forEach((e,index) => {
    if (!e.kind.startsWith('tool.')) return;
    tools.push({index,offset:e.source.offset,openUntil});
    if (e.kind !== 'tool.requested') return;
    const pair = evidence(index);
    const reply = events[pair.result];
    const shell = ['exec_command','functions.exec_command','Bash'].includes(e.tool);
    // A running process can return a session handle while it keeps writing.
    const terminal = !shell || (nativeOutcome(reply) && completeOutput(reply,history.session.agent === 'codex') != null);
    if (!terminal) openUntil = Infinity;
    else openUntil = Math.max(openUntil, reply?.source.offset ?? Infinity);
    const obs = observation(history,index,evidence);
    if (obs) {
      observations.push(obs);
      status.set(index,obs);
    }
  });
  const checks = new Map(report.checks.map(c => [c.request,c]));
  for (let i = 2; i+3 < tools.length; i++) {
    const check = checks.get(tools[i].index);
    if (!check?.ordered || check.result !== tools[i+1].index) continue;
    const result = events[check.result];
    if (completeOutput(result,history.session.agent === 'codex') == null) continue;
    const before = status.get(tools[i-2].index), after = status.get(tools[i+2].index);
    if (!before || !after || before.result !== tools[i-1].index || after.result !== tools[i+3].index ||
        before.dir !== after.dir || before.dir !== checkDirectory(history, check) ||
        tools[i-2].openUntil >= before.start || before.end >= check.start || after.start <= check.end ||
        tools[i+4]?.offset <= after.end) continue;
    brackets.set(check.request,{before, after});
  }
  return {observations, brackets};
}
