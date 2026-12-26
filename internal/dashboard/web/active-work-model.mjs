import {sessionActivity} from './helpers.mjs';

const time = value => {
  const parsed = Date.parse(value || '');
  return Number.isFinite(parsed) ? parsed : 0;
};
const cleanPath = value => typeof value === 'string' ? value.trim().replace(/\\/g, '/').replace(/\/$/, '') : '';
const shortLabel = value => cleanPath(value).split('/').filter(Boolean).at(-1) || '';

// Summarize observed conversation evidence by its actual workspace. Activity
// means a recent transcript event; snapshot replacements and file changes are
// surfaced with their own kinds and never imply that a process is running.
export function activeWork(inventory, connected, now = Date.now()) {
  const projects = new Map();
  let activeCount = 0, snapshotCount = 0, conversationCount = 0;
  for (const conversation of inventory?.conversations || []) {
    const members = conversation.members || [];
    const declared = cleanPath(conversation.primary?.directory);
    const memberDirectories = [...new Set(members.map(s => cleanPath(s.directory)).filter(Boolean))];
    const workspace = declared || (memberDirectories.length === 1 ? memberDirectories[0] : '');
    const projectName = shortLabel(conversation.primary?.project) || 'Unknown workspace';
    // Do not group unknown directories by project name: equal labels do not
    // establish that conversations came from the same workspace.
    const id = workspace ? `workspace:${workspace}` : `unknown:${conversation.id}`;
    const label = workspace ? (shortLabel(workspace) || projectName) : projectName;
    if (!projects.has(id)) projects.set(id, {id, label, conversations: []});

    const sources = members.map(source => {
      const observation = sessionActivity(source, connected, now);
      const active = observation.kind === 'new';
      if (active) activeCount++;
      if (observation.kind === 'snapshot') snapshotCount++;
      return {source, active, kind: observation.kind, label: observation.label};
    });
    // Keep a direct timestamp for stable, testable ordering; invalid/future
    // timestamps cannot become recent because sessionActivity checks bounds.
    let latest = 0;
    for (const source of members) {
      for (const value of [source.last_update_at, source.snapshot_updated_at, source.last_activity]) {
        const observed = time(value);
        if (observed <= now && observed > latest) latest = observed;
      }
    }
    projects.get(id).conversations.push({conversation, sources, latest});
    conversationCount++;
  }
  const ordered = [...projects.values()].map(project => ({
    ...project,
    conversations: project.conversations.sort((a,b) => b.latest-a.latest || a.conversation.id.localeCompare(b.conversation.id)),
  })).sort((a,b) => b.conversations[0].latest-a.conversations[0].latest || a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
  return {projects: ordered, activeCount, snapshotCount, conversationCount};
}
