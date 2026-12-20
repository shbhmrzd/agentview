import {recordedChecks} from './check-evidence.mjs';
import {delegationLinks} from './delegated-verification.mjs';
import {relatedSessions} from './helpers.mjs';
import {revisionOrder} from './revision-order.mjs';
import {loadWorkHistory} from './work-findings.mjs';

export const maxTimelineLanes = 8;
export const maxTimelineEvents = 2000;
export const maxTimelineBytes = 24 * 1024 * 1024;
const maxAttempts = 12;

function stamp(s) {
  return JSON.stringify([s.id,s.path,s.agent,s.session_id,s.group_id,s.reader_id,s.generation,
    s.capture_mode,s.status,s.parent_evidence,s.context?.parent_thread_id,s.context?.forked_from_id,
    s.context?.agent_id,s.context?.agent_path,s.context?.name,
    s.live_count,s.last_activity,s.last_update_at,s.diagnostics]);
}

// Include collisions even when the navigable family deduplicates a source.
// Unrelated projects can produce activity without invalidating this replay.
export function timelineManifest(sessions, root) {
  const family = relatedSessions(sessions,typeof root === 'string' ? root : root.id);
  const ids = new Set(family.map(s => s.id));
  const paths = new Set(family.map(s => s.path));
  return JSON.stringify(sessions.filter(s => ids.has(s.id) || paths.has(s.path)).map(stamp).sort());
}

function uniqueSource(session, sessions) {
  const matches = sessions.filter(s => s.id === session.id || s.path === session.path);
  return matches.length === 1 && stamp(matches[0]) === stamp(session);
}

// All lanes are complete, independent reads. Never cut a read to fit as a
// later duplicate launch or call ID could invalidate the earlier evidence.
export async function loadTimeline(api, rootHistory, sessions, signal, {includeContent = false, onProgress = () => {}} = {}) {
  signal.throwIfAborted();
  const blocked = reason => ({lanes:[], gaps:[reason]});
  if (includeContent !== true) return blocked('The multi-agent timeline needs --include-content.');
  const root = rootHistory.session;
  if (!root.id || !root.reader_id || !Number.isSafeInteger(root.generation) || root.generation < 1 ||
      !uniqueSource(root,sessions)) return blocked('The selected source changed or its identity is ambiguous. Reopen replay.');
  if (root.context?.forked_from_id) return blocked('Forked history may include inherited work. Inspect this source separately.');

  const lanes = [], gaps = [];
  let remaining = maxTimelineEvents, bytes = maxTimelineBytes, attempts = 0;
  const limit = 'Timeline limit reached (2,000 events or 24 MiB). Only whole histories are included.';
  const exhausted = new Error(limit);
  function charge(events) {
    remaining -= events.length;
    if (remaining < 0) throw exhausted;
    const text = JSON.stringify(events);
    if (text.length > bytes) throw exhausted;
    bytes -= new TextEncoder().encode(text).length;
    if (bytes < 0) throw exhausted;
  }
  // Charge every page, including discarded reads. The page that crosses
  // the limit is never retained and no further page is fetched.
  async function boundedRead(url, signal) {
    if (!remaining || !bytes) throw exhausted;
    const page = await api(url,signal);
    signal.throwIfAborted();
    if (Array.isArray(page.events)) charge(page.events);
    return page;
  }

  const options = {includeContent};
  try {
    charge(rootHistory.events);
  } catch (error) {
    if (error === exhausted) return blocked(limit);
    throw error;
  }
  if (rootHistory.owner_conflict || rootHistory.limited || rootHistory.omitted || rootHistory.diagnostics ||
      recordedChecks(rootHistory,options).gaps.length)
    return blocked('Timeline needs a complete, ordered Codex or Claude Code history. Inspect the single source for gaps.');
  lanes.push({history:rootHistory,parent:null,link:null});

  // Breadth first, within each parent in launch-request order. Neither the
  // inventory order nor source timestamps decide which lanes fit.
  const visited = new Set([root.id]);
  for (let parent = 0; parent < lanes.length; parent++) {
    const history = lanes[parent].history;
    const found = delegationLinks(history,sessions,options);
    for (const reason of found.gaps) gaps.push('Lane ' + (parent+1) + ' · ' + reason);
    for (const link of found.links) {
      signal.throwIfAborted();
      if (lanes.length === maxTimelineLanes || attempts === maxAttempts) {
        gaps.push('Additional children omitted. Timeline allows 8 lanes and 12 child read attempts.');
        return {lanes,gaps};
      }
      const {child} = link;
      const at = 'Lane ' + (parent+1) + ', event ' + (link.request+1) + ' · ';
      if (visited.has(child.id) || !uniqueSource(child,sessions)) {
        gaps.push(at + 'Duplicate or ambiguous child source omitted.');
        continue;
      }
      visited.add(child.id);
      onProgress(++attempts);
      let childHistory;
      try {
        childHistory = {session:child,...await loadWorkHistory(boundedRead,child,signal)};
      } catch (error) {
        signal.throwIfAborted();
        if (error === exhausted) {
          gaps.push(at + limit);
          return {lanes,gaps};
        }
        gaps.push(at + 'Could not read a consistent child history. Child omitted.');
        continue;
      }
      const order = revisionOrder(link,history,childHistory,options);
      if (order.gaps.length) {
        gaps.push(at + order.gaps.join(' '));
        continue;
      }
      lanes.push({history:childHistory,parent,link});
    }
  }
  return {lanes,gaps};
}
