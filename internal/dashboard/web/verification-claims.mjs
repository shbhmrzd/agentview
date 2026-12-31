import {checkState} from './verification.mjs';
import {checkScope, compatibleEdit} from './check-evidence.mjs';

// Match a whole, standalone statement. A quote, a question or a substring
// inside a longer report is too ambiguous to classify.
const done = /^(?:done|(?:the )?(?:implementation|task|work) (?:is )?completed?)[.!]?$/i;
const testsPassed = /^(?:all )?(?:(go|pytest|npm|maven|gradle) )?tests (?:passed|pass|are passing|have passed)[.!]?$/i;

export function namedClaimRunner(text) {
  return testsPassed.exec(text.trim().split(/(?<=[.!])\s+/).at(-1))?.[1];
}

function explicitClaim(text) {
  const statements = text.trim().split(/(?<=[.!])\s+/);
  if (statements.length === 1) return done.test(statements[0]) || testsPassed.test(statements[0]);
  return statements.length === 2 && done.test(statements[0]) && testsPassed.test(statements[1]);
}

function taskBoundary(events) {
  let claim = events.length - 1;
  while (['turn.ended', 'hook.summary'].includes(events[claim]?.kind)) claim--;
  const message = events[claim];
  if (message?.kind !== 'message.assistant' || !message.captured || message.clipped ||
      typeof message.content !== 'string' || !explicitClaim(message.content)) return;
  const prompt = events.findLastIndex(e => e.kind === 'message.user');
  if (prompt < 0 || prompt >= claim || !events[prompt].captured || events[prompt].clipped ||
      !events[prompt].content?.trim() || events[prompt].return_state) return;
  // Adjacent blocks in one native row do not establish a standalone reply.
  if (events[claim-1].source.offset === message.source.offset ||
      events[claim+1]?.source.offset === message.source.offset ||
      events[prompt+1].source.offset === events[prompt].source.offset ||
      events[prompt-1]?.source.offset === events[prompt].source.offset) return;
  const task = events.slice(prompt);
  if (task.some(e => e.kind === 'turn.started' || e.kind === 'turn.interrupted' ||
      e.kind === 'context.compacted' || e.kind.startsWith('agent.')) ||
      task.slice(0, claim - prompt).some(e => e.kind === 'turn.ended') ||
      new Set(task.map(e => e.turn_id).filter(Boolean)).size > 1) return;
  return {prompt, claim};
}

// Only the same frozen read may supply evidence. Never substitute a previous
// user's checks, the outcome of a different command or another agent's work.
export function completionFinding(history, report, {includeContent = false} = {}) {
  if (includeContent !== true || history.partial || report.gaps.length) return null;
  const {events} = history;
  const scope = taskBoundary(events);
  if (!scope) return null;
  const {prompt, claim} = scope;
  const inTask = item => item.request > prompt && item.request < claim;
  const checks = report.checks.filter(inTask), edits = report.edits.filter(inTask);
  const last = checks.at(-1), edit = edits.at(-1);
  const links = [{label:'Latest user message', index:prompt}];
  function link(item, label) {
    links.push({label:label + ' request', index:item.request});
    if (item.result != null && item.result < claim) links.push({label:label + ' result', index:item.result});
  }
  if (last) link(last, 'Check');
  if (edit) link(edit, 'Edit');
  links.push({label:'Possible completion claim', index:claim});
  links.sort((a,b) => a.index - b.index);
  const finding = (status, title, detail, tone = 'warning') => ({kind:'claim',status,title,detail,tone,links});

  const covered = new Set();
  for (const item of [...checks, ...edits]) {
    covered.add(item.request);
    covered.add(item.result);
  }
  for (let i = prompt + 1; i < claim; i++) {
    if (events[i].kind.startsWith('tool.') && (!covered.has(i) || events[i].clipped || !events[i].captured)) {
      return finding('uncertain', 'Claim with incomplete tool evidence',
        'An unsupported, incomplete or unpaired tool record limits what can be checked for this message.');
    }
  }
  if (edits.some(item => item.outcome?.status !== 'success')) {
    return finding('uncertain', 'Claim with an uncertain edit',
      'At least one edit failed or has no conclusive result. The state of the workspace is unknown.');
  }
  if (!last) return finding('missing', 'Claim without a recorded check',
    'No supported test request appears between the latest user message and this reply. Other verification may have occurred.');
  const state = checkState(last);
  if (!last.ordered || !['passed','failed'].includes(state)) {
    return finding('uncertain', 'Claim with inconclusive check evidence',
      'The last check lacks a clear outcome, fresh test evidence or a reliable order relative to edits.');
  }
  if (checks.some((c,i) => i > 0 && checks[i-1].end >= c.start)) {
    return finding('uncertain', 'Claim with overlapping checks',
      'Overlapping or unfinished checks prevent a reliable order between attempts.');
  }
  const named = namedClaimRunner(events[claim].content);
  if (named && named.toLowerCase() !== last.runner.toLowerCase()) {
    return finding('uncertain', 'Claim names a different test runner',
      'The last recorded check used ' + last.runner + '.');
  }
  if (state === 'failed') return finding('failed', 'Claim after a failed ' + last.runner + ' check',
    'The last supported check recorded a failure before the reply. Inspect its result and scope.');
  if (edit && edit.start > last.end) return finding('edited', 'Claim after a later edit',
    'An edit was requested after the last passing check. No later supported check was observed before this reply.');
  const lastScope = checkScope(last);
  if (checks.some(c => c.command === last.command && c.directory === last.directory && checkScope(c) !== lastScope) ||
      edits.some(e => !compatibleEdit(last,e))) {
    return finding('uncertain', 'Claim with separate check evidence',
      'Directory context changed or is incomplete. A passing check cannot establish recovery in another directory.');
  }
  if (checks.some(c => c !== last && (!c.ordered || checkScope(c) !== lastScope))) {
    return finding('uncertain', 'Claim with mixed check evidence',
      'Checks differ in scope, overlap or have incomplete results. A single passing check cannot establish this claim.');
  }
  return finding('passed', 'Claim follows a passing ' + last.runner + ' check',
    'Only the recorded command and test output are covered. A filtered run may be narrow. Task completion and workspace revision remain unverified.', 'neutral');
}
