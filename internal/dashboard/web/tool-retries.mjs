import {analyzeRepeatedWork} from './repeated-work.mjs';
import {retryBoundary} from './failure-recovery.mjs';
import {boundaryItem} from './verification.mjs';

// In addition to recognized checks, show what happened to other failed tools.
// Keep these observations separate from test evidence and completion claims.
export function toolRetries({events, partial}, report, {includeContent = false} = {}) {
  const findings = [];
  if (includeContent !== true || partial || report.gaps.length) return findings;
  const checks = new Set(report.checks.map(check => check.request));
  const {groups, unavailable} = analyzeRepeatedWork(events, {includeContent, includeSingles:true});
  if (!groups.length) return findings;
  const boundary = retryBoundary(events);
  for (const {tool, occurrences} of groups) {
    for (let i = 0; i < occurrences.length; i++) {
      const failed = occurrences[i], next = occurrences[i+1];
      if (checks.has(failed.request) || failed.outcome !== 'failure') continue;
      const request = events[failed.request], result = events[failed.result];
      if (request.correlation_status !== 'pending' || result.tool !== tool ||
          result.source.offset <= request.source.offset) continue;
      const links = [{label:'Failed request', index:failed.request}, {label:'Failure', index:failed.result}];
      let status = 'uncertain', title = 'Tool retry uncertain';
      if (next) {
        links.push({label:'Matching request', index:next.request});
        const returned = events[next.result];
        if (next.result != null) links.push({label:'Matching result', index:next.result});
        if (next.retryCandidate && events[next.request].source.offset > result.source.offset &&
            returned?.tool === tool && returned.source.offset > events[next.request].source.offset) {
          const marker = boundary(failed,next);
          if (marker) {
            findings.push(boundaryItem(marker, links, 'tool call', tool + ' · Later tool outcome: ' + next.outcome + '.'));
            continue;
          }
          if (next.outcome === 'success') {
            status = 'tool_succeeded';
            title = 'Matching tool call succeeded';
          } else if (next.outcome === 'failure') {
            status = 'tool_failed';
            title = 'Matching tool call failed again';
          }
        }
      } else if (!unavailable) {
        status = 'tool_no_retry';
        title = 'No identical tool retry recorded';
      }
      findings.push({kind:'retry', status, title, tone:status === 'tool_succeeded' ? 'neutral' : 'warning',
        detail:tool + ' · Matches require the same tool and exact recorded input. Tool outcomes alone cannot verify tests or establish intent.',
        links});
    }
  }
  return findings;
}
