import {revisionReview} from './revision-comparison.mjs';

const outcomes = {passed:'Passed',failed:'Failed',unknown:'Inconclusive',empty:'No tests',cached:'Cached'};
const comparisons = {
  'after-edit':'After latest edit', 'before-edit':'Before latest edit', 'order-unknown':'Order unknown',
  'different-directory':'Different directory', 'missing-directory':'Directory unknown',
  'later-edit':'Another edit intervened', 'at-revision':'Matching clean Git observations',
  'different-revision':'Different Git revision', 'other-agent':'Different agent',
  'dirty-target':'Selected Git observation dirty', dirty:'Dirty working copy',changed:'Commit changed',
  unobserved:'No revision match',
};

// Rebuild only from this prefix. Never project a later result, edit, retry,
// terminal summary or Git observation onto an earlier replay position.
export function timelineChecks(frame, lanes, {includeContent = false} = {}) {
  const checks = [], edits = [], gaps = [];
  if (includeContent !== true) return {checks,edits,gaps:['Checks need --include-content.']};
  for (const [lane,count] of frame.lengths.entries()) {
    if (!count) continue;
    const {history} = lanes[lane];
    const read = {...history,events:history.events.slice(0,count)};
    const review = revisionReview(read,null,null,{includeContent});
    for (const gap of review.gaps) gaps.push('Lane ' + (lane+1) + ' · ' + gap);
    const latest = review.targets.findIndex(t => t.kind === 'edit');
    for (const target of review.targets) {
      if (target.kind === 'edit') edits.push({lane,index:target.item.result});
    }
    for (const row of review.select(Math.max(0,latest))) {
      const {check,outcome,relation,recheckedBy,attempt} = row;
      const stale = outcome === 'passed' && relation === 'before-edit' && !recheckedBy;
      const context = [comparisons[relation]];
      if (stale) context.push('Matching fresh rerun unconfirmed');
      if (recheckedBy) context.push('Rechecked by attempt ' + recheckedBy);
      if (row.pair && latest !== -1) {
        const {before,after} = row.pair;
        if (before.dirty || after.dirty) context.push('Dirty working copy');
        else if (before.oid !== after.oid) context.push('Commit changed');
        else context.push('Clean Git observations · ' + before.oid.slice(0,12));
      }
      checks.push({lane,index:check.result ?? check.request,request:check.request,
        attempt,command:check.command,outcome,label:outcomes[outcome],context:context.join(' · '),stale});
    }
  }
  return {checks,edits,gaps};
}
