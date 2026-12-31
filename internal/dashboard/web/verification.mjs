import {recordedChecks} from './check-evidence.mjs';

import {retryBoundary} from './failure-recovery.mjs';

// A successful tool return alone is insufficient. Require at least one
// non-cached test summary and keep contradictory output inconclusive.
export function checkState({outcome, lines, failureMarker}) {
  if (outcome?.status === 'failure') return 'failed';
  if (outcome?.status !== 'success' || !lines || lines.failed || failureMarker) return 'unknown';
  if (lines.ok) return 'passed';
  if (lines.cached) return 'cached';
  if (lines.noTests || lines.noFiles) return 'empty';
  return 'unknown';
}

const descriptions = {
  passed: 'The tool reported success and the output contains evidence of at least one passing test or package.',
  failed: 'The tool reported a failure.',
  cached: 'Only cached or up-to-date results were recorded.',
  empty: 'The recorded summary shows no test files, no selected tests or only skipped tests.',
  unknown: 'No conclusive combination of tool outcome and test evidence was recorded.',
};

function links(item, label) {
  const entries = [{label:label + ' request', index:item.request}];
  if (item.result != null) entries.push({label:label + ' result', index:item.result});
  return entries;
}

function scope(check) {
  return check.command + ' · ' + (check.directory || 'Directory unspecified') + '. ';
}

function checkItem(check) {
  const state = checkState(check);
  const titles = {
    passed:check.runner + ' check passed', failed:check.runner + ' check failed', cached:'Cached check',
    empty:'No tests observed', unknown:'Check inconclusive',
  };
  return {kind:'check', status:state, title:titles[state],
    detail:scope(check) + (check.gap || descriptions[state]),
    tone:state === 'passed' ? 'positive' : state === 'failed' ? 'warning' : 'neutral',
    links:links(check, 'Check')};
}

function retryItem(check, next, previous) {
  const first = links(check, 'Failed check');
  if (!next) {
    return {kind:'retry', status:'no_retry', title:'No matching retry recorded', tone:'warning',
      detail:scope(check) + 'No later supported request matched this failed check in this read.', links:first};
  }
  if (previous !== check) first.push(...links(previous, 'Last failure before rerun'));
  const state = checkState(next);
  const passed = state === 'passed', failed = state === 'failed';
  return {kind:'retry', status:passed ? 'retry_passed' : failed ? 'retry_failed' : 'retry_unknown',
    title:passed ? 'Matching rerun passed' : failed ? 'Matching rerun failed' : 'Rerun inconclusive',
    detail:scope(check) + 'A later request matched the command and directory arguments. ' + descriptions[state],
    tone:passed ? 'positive' : 'warning', links:[...first, ...links(next, 'Rerun')]};
}

function editItem(check, edit, next) {
  const evidence = [...links(check,'Passing check'), ...links(edit,'Edit')];
  const detail = scope(check) + 'An edit tool reported success after this check. ';
  if (!next) {
    return {kind:'edit', status:'edit_after_pass', title:'Edit after passing check', tone:'warning',
      detail:detail + 'No later supported matching rerun appears in this read.', links:evidence};
  }
  const state = checkState(next);
  return {kind:'edit', status:state === 'passed' ? 'edit_rechecked' : 'edit_unverified',
    title:state === 'passed' ? 'Matching check passed after edit' : 'Edit followed by an unverified rerun',
    detail:detail + descriptions[state], tone:state === 'passed' ? 'positive' : 'warning',
    links:[...evidence, ...links(next, 'Rerun')]};
}

export function boundaryItem({index, uncertain}, evidence, subject, outcome) {
  if (!evidence.some(link => link.index === index)) {
    evidence.push({label:'Task boundary',index});
    evidence.sort((a,b) => a.index - b.index);
  }
  return {kind:'retry', status:'retry_boundary', tone:'warning',
    title:uncertain ? 'Retry order uncertain at task boundary' : 'Matching ' + subject + ' across a task boundary',
    detail:'The records do not establish a retry within one task. ' + outcome, links:evidence};
}

// Work in source offsets. Another invocation can start and finish inside an
// earlier one. Hold the furthest end, including an unknown end at infinity.
function analyzeScope(checks, edit, items, boundary) {
  const overlap = new Set();
  let furthest, before;
  for (const check of checks) {
    if (furthest && furthest.end >= check.start) {
      overlap.add(furthest);
      overlap.add(check);
    }
    if (!furthest || furthest.end < check.end) furthest = check;
    if (edit && check.end < edit.start && check.ordered && checkState(check) === 'passed') before = check;
  }

  const latest = checks.at(-1);
  const uncertain = check => check.overlap || overlap.has(check);
  let shown = false;
  for (let i = 0; i < checks.length; i++) {
    const check = checks[i];
    if (uncertain(check)) {
      items.push({kind:'check', status:'overlap', title:'Check order uncertain', tone:'neutral',
        detail:scope(check) + 'An edit or matching check overlaps this request or has no established end.',
        links:[...links(check,'Check'), ...(check.overlap ? links(check.overlap,'Edit') : [])]});
      if (check === latest) shown = true;
      continue;
    }
    if (checkState(check) !== 'failed') continue;
    // Collapse consecutive failures so a later passing rerun is visible in
    // the same finding. Keep links bounded even for very long retry chains.
    let marker;
    while (i + 1 < checks.length && !uncertain(checks[i + 1])) {
      marker = boundary(checks[i], checks[i+1]);
      if (marker) break;
      i++;
      if (checkState(checks[i]) !== 'failed') break;
    }
    if (marker) {
      const next = checks[i+1];
      const evidence = links(check,'Failed check');
      if (check !== checks[i]) evidence.push(...links(checks[i],'Last failure'));
      evidence.push(...links(next,'Later check'));
      items.push(boundaryItem(marker, evidence, 'check', scope(next) + (next.gap || descriptions[checkState(next)])));
      // A failure on the other side can still have its own in-task retry.
      if (next === latest) shown = true;
      continue;
    }
    if (check === checks[i] && check !== latest) items.push(checkItem(check));
    else items.push(retryItem(check, check === checks[i] ? null : checks[i], checks[i - 1]));
    if (checks[i] === latest) shown = true;
  }

  // Compare the last passing check before the latest accepted edit with
  // the last matching attempt. A narrower command cannot refresh this row.
  if (before && !overlap.has(before)) {
    if (before === latest) {
      items.push(editItem(before, edit));
      return;
    }
    if (latest.start > edit.end && !overlap.has(latest) && !latest.overlap) {
      items.push(editItem(before, edit, latest));
      return;
    }
  }
  if (!shown) items.push(checkItem(latest));
}

export function verificationReport(history, {includeContent = false} = {}) {
  const report = recordedChecks(history, {includeContent});
  const items = [];
  if (report.gaps.length) {
    // Incomplete reads can still expose individual records, but cannot
    // establish absence, latest outcomes or a recovery sequence.
    if (history.partial && history.session.status === 'watching' && typeof history.session.session_id === 'string' && history.session.session_id.trim()) {
      for (const [kind, records] of [['check', report.checks], ['edit', report.edits]]) {
        for (const record of records) {
          const label = kind === 'edit' ? 'Edit' : 'Check';
          items.push({kind, status:'partial', title:label + ' in partial history', tone:'neutral',
            detail:'Other records may be missing. Inspect the available evidence.', links:links(record, label)});
        }
      }
    }
    return {...report, items};
  }

  // A return from an edit tool is evidence about that tool only. It cannot
  // establish the files affected, revision tested or edits in other sources.
  let latestEdit;
  for (const edit of report.edits) {
    if (edit.outcome?.status === 'success') {
      if (!latestEdit || edit.end > latestEdit.end) latestEdit = edit;
      continue;
    }
    const failed = edit.outcome?.status === 'failure';
    items.push({kind:'edit', status:failed ? 'edit_failed' : 'edit_unknown',
      title:failed ? 'Edit tool reported failure' : 'Edit outcome unknown', tone:'neutral',
      detail:edit.gap || 'A successful edit cannot be established from this result.', links:links(edit,'Edit')});
  }
  if (latestEdit && !report.checks.length) {
    items.push({kind:'edit', status:'edit_without_check', title:'Edit without a recorded check', tone:'warning',
      detail:'An edit tool reported success. No supported test command appears in this read.',
      links:links(latestEdit,'Edit')});
  }
  const groups = new Map();
  for (const check of report.checks) {
    const key = JSON.stringify([check.command, check.directory]);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(check);
  }
  const boundary = retryBoundary(history.events);
  for (const checks of groups.values()) analyzeScope(checks, latestEdit, items, boundary);
  // A clipped shell request can hide a matching rerun. Avoid asserting
  // absence, while retaining the last known result and the evidence gap.
  const hidden = report.lastUnreadableShell;
  if (hidden != null) {
    for (const item of items) {
      if (['no_retry','edit_after_pass','edit_without_check'].includes(item.status) &&
          item.links.at(-1).index < hidden) {
        item.status = 'unreadable_request';
        item.title = 'Later check evidence incomplete';
        item.detail = 'A later shell request has incomplete input. A matching rerun cannot be ruled out.';
        item.tone = 'neutral';
        item.links.push({label:'Incomplete request',index:hidden});
      }
    }
  }
  return {...report, items};
}
