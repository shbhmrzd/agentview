import {recordedChecks} from './check-evidence.mjs';
import {delegationLinks} from './delegated-verification.mjs';
import {relatedSessions} from './helpers.mjs';
import {revisionOrder} from './revision-order.mjs';
import {loadWorkHistory} from './work-findings.mjs';

export const maxTimelineLanes = 8;
export const maxTimelineEvents = 2000;
export const maxTimelineBytes = 24 * 1024 * 1024;

function stamp(s) {
  return JSON.stringify([s.id,s.path,s.agent,s.session_id,s.group_id,s.reader_id,s.generation,
    s.capture_mode,s.status,s.parent_evidence,s.context?.parent_thread_id,s.context?.forked_from_id,
    s.context?.agent_id,s.context?.agent_path,s.context?.name,
    s.live_count,s.last_activity,s.last_update_at,s.diagnostics,s.menu_target]);
}

// Include collisions even when the navigable family deduplicates a source.
// Unrelated projects can produce activity without invalidating this replay.
export function timelineManifest(sessions, root) {
  const family = relatedSessions(sessions,typeof root === 'string' ? root : root.id);
  const ids = new Set(family.map(s => s.id));
  const paths = new Set(family.map(s => s.path));
  return JSON.stringify(sessions.filter(s => ids.has(s.id) || paths.has(s.path)).map(stamp).sort());
}

export function uniqueSource(session, sessions) {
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

  return loadLinkedHistories({api,sessions,signal,includeContent,onProgress,root,rootHistory,
    maxLanes:maxTimelineLanes, maxAttempts:12, maxEvents:maxTimelineEvents, maxBytes:maxTimelineBytes,
    limit:'Timeline limit reached (2,000 events or 24 MiB). Only whole histories are included.',
    title:'Timeline'});
}

// Replay supplies an already frozen root. An investigation reads every
// source on demand, including the selected agent and all of its ancestors.
export async function loadLinkedHistories({api,sessions,signal,includeContent,onProgress,root,rootHistory,
  maxLanes,maxAttempts,maxEvents,maxBytes,limit,title,consequences = false,priority = []}) {
  const blocked = reason => ({lanes:[], gaps:[reason]});
  if (includeContent !== true) return blocked(title + ' needs --include-content.');
  const lanes = [], gaps = [];
  let remaining = maxEvents, bytes = maxBytes, attempts = 0;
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
    if (rootHistory) charge(rootHistory.events);
    else rootHistory = {session:root,...await loadWorkHistory(boundedRead,root,signal,undefined,{consequences})};
  } catch (error) {
    signal.throwIfAborted();
    if (error === exhausted) return blocked(limit);
    return blocked('Could not read a consistent root history. Reload evidence.');
  }
  if (rootHistory.owner_conflict || rootHistory.limited || rootHistory.omitted || rootHistory.diagnostics ||
      recordedChecks(rootHistory,options).gaps.length)
    return blocked(title + ' needs a complete, ordered Codex or Claude Code history. Inspect the single source for gaps.');
  lanes.push({history:rootHistory,parent:null,link:null});

  // Queue by launch order. A selected worker's ancestry gets first use
  // of the budget, but only if each parent has a verified launch receipt.
  const visited = new Set([root.id]), pending = [];
  function enqueue(parent) {
    const found = delegationLinks(lanes[parent].history,sessions,options);
    for (const reason of found.gaps) gaps.push('Lane ' + (parent+1) + ' · ' + reason);
    for (const link of found.links) {
      if (priority[parent+1]?.id === link.child.id) pending.unshift({parent,link});
      else pending.push({parent,link});
    }
  }
  enqueue(0);
  while (pending.length) {
    signal.throwIfAborted();
    const {parent,link} = pending.shift();
    // An unverified path must not trigger reads of unrelated siblings.
    if (priority[lanes.length] && priority[lanes.length].id !== link.child.id) break;
    if (lanes.length === maxLanes || attempts === maxAttempts) {
      gaps.push('Additional children omitted. ' + title + ' allows ' + maxLanes + ' lanes and ' + maxAttempts + ' child read attempts.');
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
      childHistory = {session:child,...await loadWorkHistory(boundedRead,child,signal,undefined,{consequences})};
    } catch (error) {
      signal.throwIfAborted();
      if (error === exhausted) {
        gaps.push(at + limit);
        return {lanes,gaps};
      }
      gaps.push(at + 'Could not read a consistent child history. Child omitted.');
      continue;
    }
    const order = revisionOrder(link,lanes[parent].history,childHistory,options);
    if (order.gaps.length) {
      gaps.push(at + order.gaps.join(' '));
      continue;
    }
    lanes.push({history:childHistory,parent,link});
    enqueue(lanes.length-1);
  }
  return {lanes,gaps};
}
