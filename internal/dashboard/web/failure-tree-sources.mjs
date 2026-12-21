import {loadLinkedHistories, timelineManifest, uniqueSource} from './timeline-sources.mjs';

export const maxTreeLanes = 32;
export const maxTreeEvents = 10000;
export const maxTreeBytes = 32 * 1024 * 1024;

export function treeFingerprint(source, sessions) {
  if (!source || !sessions) return '';
  return JSON.stringify([source.id, timelineManifest(sessions,source)]);
}

// The inventory supplies a route to investigate, never a delegation. A
// worker sharing its Claude session ID cannot also serve as the parent.
function ancestry(source, sessions) {
  const claude = source.agent === 'claude';
  const bySession = new Map();
  for (const s of sessions) {
    if (s.agent !== source.agent || (claude && s.context?.parent_thread_id === s.session_id)) continue;
    bySession.set(s.session_id, bySession.has(s.session_id) ? null : s);
  }
  const chain = [], seen = new Set();
  for (let current = source; current; current = bySession.get(current.context.parent_thread_id)) {
    if (!current.id || !current.path || !current.session_id?.trim() || !current.reader_id ||
        current.status !== 'watching' || current.capture_mode !== 'file_observation' ||
        !Number.isSafeInteger(current.generation) || current.generation < 1 || current.context?.forked_from_id ||
        seen.has(current.id) || !uniqueSource(current,sessions)) return;
    const parent = current.context?.parent_thread_id;
    if ((!claude || !parent) && bySession.get(current.session_id)?.id !== current.id) return;
    chain.push(current);
    if (!parent) {
      if (claude && current.context?.agent_id) return;
      return chain.reverse();
    }
    if (chain.length >= maxTreeLanes) return;
    if (claude ? !current.context.agent_id?.trim() || current.parent_evidence !== 'Claude transcript directory layout'
      : current.parent_evidence !== 'native parent_thread_id') return;
    seen.add(current.id);
  }
}

export async function loadFailureTree({api, source, sessions, includeContent, signal, onProgress = () => {}}) {
  signal.throwIfAborted();
  const blocked = (...gaps) => ({lanes:[], gaps, selected:-1});
  if (includeContent !== true) return blocked('Failure tree needs --include-content.');
  if (!['codex','claude'].includes(source?.agent) || !Array.isArray(sessions))
    return blocked('Select a Codex or Claude Code file history.');
  const priority = ancestry(source,sessions);
  if (!priority) return blocked('The selected agent needs a unique, readable ancestor chain within the 32-agent limit.');
  const before = treeFingerprint(source,sessions);
  onProgress(1);
  const {lanes,gaps} = await loadLinkedHistories({
    api, sessions, signal, includeContent, root:priority[0], priority, consequences:true,
    onProgress:n => onProgress(n+1), maxLanes:maxTreeLanes, maxAttempts:48,
    maxEvents:maxTreeEvents, maxBytes:maxTreeBytes, title:'Failure tree',
    limit:'Failure tree limit reached (10,000 events or 32 MiB). Only whole histories are included.',
  });
  signal.throwIfAborted();
  if (treeFingerprint(source,sessions) !== before)
    return blocked('The agent family changed during the read. Reload evidence.');
  if (!lanes.length) return blocked(...gaps);
  const selected = lanes.findIndex(lane => lane.history.session.id === source.id);
  if (selected < 0) return blocked(...gaps,'Could not verify the selected agent’s delegation path.');

  // A source can name a parent that never recorded a launch, even with
  // no other gaps. Surface the missing coverage without inferring an edge.
  const included = new Set(lanes.map(lane => lane.history.session.id));
  const parents = new Set(lanes.map(lane => lane.history.session.session_id));
  if (sessions.some(s => s.agent === source.agent && parents.has(s.context?.parent_thread_id) && !included.has(s.id)))
    gaps.push('Some sources naming a parent in this tree lack a verified link or a complete read. Their failures are excluded.');
  // Malformed arguments can prevent a native launch from getting a
  // coordination record, leaving it invisible to delegationLinks.
  const launch = source.agent === 'codex' ? ['spawn_agent','functions.spawn_agent','collaboration.spawn_agent'] : ['Agent','Task'];
  if (lanes.some(({history}) => history.events.some(e =>
    e.kind === 'tool.requested' && launch.includes(e.tool) && !e.coordination?.operation)))
    gaps.push('A launch request could not be interpreted. Additional agents may be missing.');
  return {lanes,gaps,selected};
}
