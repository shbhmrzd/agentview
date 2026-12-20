import {checkState} from './verification.mjs';
import {recordedChecks} from './check-evidence.mjs';
import {requestEvidence} from './repeated-work.mjs';
import {revisionOrder} from './revision-order.mjs';
import {checkDirectory, completeOutput, gitEvidence} from './revision-git.mjs';

function links(source, item, label) {
  const records = [{source,index:item.request,label:label + ' request'}];
  if (item.result != null) records.push({source,index:item.result,label:label + ' result'});
  return records;
}

// A directory is useful for separating evidence. It cannot join two sources.
// Each boundary and each group belongs to exactly one frozen history.
function collect(source, history, report, evidence) {
  const targets = [], groups = new Map();
  const {observations, brackets} = gitEvidence(history, report, evidence, {includeContent:true});
  const edits = report.edits.filter(e => e.outcome?.status === 'success');
  for (const edit of edits) {
    targets.push({kind:'edit', source, dir:checkDirectory(history,edit), item:edit,
      links:links(source,edit,'Selected edit')});
  }
  for (const item of observations) {
    targets.push({kind:'git', source, dir:item.dir, item, links:links(source,item,'Selected Git status')});
  }
  // Keep the boundary immediately preceding each attempt, even if the
  // selected edit is older. An intervening edit prevents a positive match.
  let cursor = 0, last, tied = false;
  for (const check of report.checks) {
    while (cursor < edits.length && edits[cursor].start < check.start) {
      const edit = edits[cursor++];
      if (!last || last.end < edit.end) {
        last = edit;
        tied = false;
      } else if (last.end === edit.end) tied = true;
    }
    const dir = checkDirectory(history,check);
    const key = JSON.stringify([dir,check.command,dir ? null : check.request]);
    if (!groups.has(key)) groups.set(key,[]);
    const group = groups.get(key);
    const pair = brackets.get(check.request);
    const records = links(source,check,'Check');
    if (pair) records.push(...links(source,pair.before,'Git before'), ...links(source,pair.after,'Git after'));
    const incomplete = completeOutput(history.events[check.result],history.session.agent === 'codex') == null;
    group.push({source, dir, check, pair, last, tied, links:records, attempt:group.length+1,
      outcome:incomplete && check.outcome?.status !== 'failure' ? 'unknown' : checkState(check),
      uncertain:!check.ordered || incomplete});
  }
  // Resolve implicit and explicit directories before deciding which
  // attempts overlap. A long-running earlier call may enclose several.
  for (const group of groups.values()) {
    let furthest;
    for (const row of group) {
      if (furthest && furthest.check.end >= row.check.start) {
        furthest.uncertain = true;
        row.uncertain = true;
      }
      if (!furthest || row.check.end > furthest.check.end) furthest = row;
    }
  }
  targets.sort((a,b) => b.item.end-a.item.end);
  return {targets, groups:[...groups.values()]};
}

function compareGit({pair, source}, target) {
  if (!pair) return 'unobserved';
  const {before,after} = pair;
  if (before.dirty || after.dirty) return 'dirty';
  if (before.oid !== after.oid) return 'changed';
  if (target.item.dirty) return 'dirty-target';
  if (before.oid !== target.item.oid) return 'different-revision';
  return source === target.source ? 'at-revision' : 'other-agent';
}

function compare(row, target, order) {
  const {source, check, dir, last} = row;
  if (row.uncertain) return {relation:'order-unknown',
    detail:check.gap || 'An edit or another attempt may overlap this check, or its end is unknown.'};
  if (!target) return {relation:'unobserved'};
  if (!dir || !target.dir) return {relation:'missing-directory'};
  if (dir !== target.dir) return {relation:'different-directory'};
  if (target.kind === 'git') return {relation:compareGit(row,target)};
  const edit = target.item;
  if (source === target.source) {
    if (check.end < edit.start) return {relation:'before-edit'};
    if (check.start <= edit.end) return {relation:'order-unknown'};
    if (row.tied) return {relation:'order-unknown',detail:'Several edits ended in one record. Their order is unknown.'};
    return {relation:last === edit ? 'after-edit' : 'later-edit'};
  }
  const edge = source === 'parent' ? order.compare(check,edit) : order.compare(edit,check);
  const relation = edge.order === 'unknown' ? 'order-unknown' :
    edge.order === source + '_before' ? 'before-edit' : 'after-edit';
  return {relation, detail:edge.detail, links:edge.links};
}

function compareGroup(group, target, order) {
  const rows = group.map(row => {
    const result = compare(row,target,order);
    return {...row,...result,links:row.links.concat(result.links || [])};
  });
  // Only the final attempt of the same command in this source and recorded
  // directory may resolve a stale pass. Keep all attempts and their evidence.
  const latest = rows.at(-1);
  const pair = latest.pair;
  const unstable = pair && (pair.before.dirty || pair.after.dirty || pair.before.oid !== pair.after.oid);
  if (!unstable && latest.source === target?.source && latest.outcome === 'passed' &&
      ['after-edit','at-revision'].includes(latest.relation)) {
    for (const row of rows) {
      if (row.outcome === 'passed' && ['before-edit','different-revision'].includes(row.relation) &&
          row.check.end < latest.check.start) row.recheckedBy = latest.attempt;
    }
  }
  return rows;
}

const blocked = detail => ({targets:[],gaps:[detail],select:() => []});

export function revisionReview(parent, child, link, {includeContent = false} = {}) {
  if (includeContent !== true) return blocked('Workspace comparisons need --include-content.');
  if (!!child !== !!link) return blocked('The child and its launch must be selected together.');
  const options = {includeContent};
  const sources = [];
  for (const [source, history] of [['parent',parent],['child',child]]) {
    if (!history) continue;
    if (history.partial || history.owner_conflict || history.limited || history.omitted || history.diagnostics)
      return blocked('Comparison needs complete history. Check the read limits and source diagnostics.');
    const evidence = requestEvidence(history.events);
    const report = recordedChecks(history, {includeContent,evidence});
    if (report.gaps.length) return blocked(report.gaps.join(' '));
    sources.push(collect(source,history,report,evidence));
  }
  const order = child && revisionOrder(link,parent,child,options);
  if (order?.gaps.length) return blocked(order.gaps.join(' '));
  const targets = sources.flatMap(s => s.targets);
  const groups = sources.flatMap(s => s.groups);
  return {targets, gaps:[], select(index = 0) {
    const target = targets[index];
    if (!target && targets.length) return [];
    return groups.flatMap(group => compareGroup(group,target,order));
  }};
}
