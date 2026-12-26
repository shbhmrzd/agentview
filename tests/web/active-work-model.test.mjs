import test from 'node:test';
import assert from 'node:assert/strict';
import {groupConversations} from '../../internal/dashboard/web/conversations.mjs';
import {activeWork} from '../../internal/dashboard/web/active-work-model.mjs';

const now = Date.parse('2026-11-13T12:00:00Z');
const session = (id, extra = {}) => ({
  id, session_id:id, agent:'codex', project:'same-project', directory:'/work/one',
  status:'watching', context:{}, last_activity:'2026-11-13T11:50:00Z',
  last_update_at:'2026-11-13T11:50:00Z', ...extra,
});

test('groups by actual workspace, preserving separate directories with the same project name', () => {
  const one = session('one', {directory:'/work/one', last_update_at:new Date(now-1000).toISOString()});
  const two = session('two', {directory:'/work/two'});
  const model = activeWork(groupConversations([one, two]), true, now);
  assert.equal(model.projects.length, 2);
  assert.deepEqual(model.projects.map(p => p.label), ['one', 'two']);
  assert.equal(model.projects.some(p => p.label.includes('/work/')), false);
  assert.equal(model.conversationCount, 2);
});

test('recent transcript events count as active and quiet parents remain as context', () => {
  const parent = session('parent');
  const child = session('child', {context:{parent_thread_id:'parent', name:'Reviewer'}, last_update_at:new Date(now-1000).toISOString()});
  const model = activeWork(groupConversations([parent, child]), true, now);
  assert.equal(model.activeCount, 1);
  const [row] = model.projects[0].conversations;
  assert.deepEqual(row.sources.map(s => [s.source.id, s.kind, s.active]).sort(), [['child','new',true],['parent','quiet',false]].sort());
});

test('snapshot changes and file-only recency are distinct from transcript activity', () => {
  const snapshot = session('rovo', {agent:'rovo', capture_mode:'snapshot_observation', snapshot_updated_at:new Date(now-500).toISOString()});
  const fileOnly = session('file', {last_activity:new Date(now-500).toISOString(), last_update_at:'2026-11-13T11:00:00Z'});
  const model = activeWork(groupConversations([snapshot, fileOnly]), true, now);
  assert.equal(model.activeCount, 0);
  assert.equal(model.snapshotCount, 1);
  const kinds = model.projects.flatMap(p => p.conversations.flatMap(c => c.sources.map(s => s.kind)));
  assert.deepEqual(kinds.sort(), ['recent-file','snapshot']);
});

test('future timestamps are not recent and disconnection makes every source stale', () => {
  const future = session('future', {last_update_at:new Date(now+60000).toISOString(), last_activity:new Date(now+60000).toISOString()});
  const connected = activeWork(groupConversations([future]), true, now);
  assert.equal(connected.activeCount, 0);
  assert.equal(connected.projects[0].conversations[0].sources[0].kind, 'quiet');
  const offline = activeWork(groupConversations([future]), false, now);
  assert.equal(offline.projects[0].conversations[0].sources[0].kind, 'disconnected');
  assert.equal(offline.activeCount, 0);
});

test('transcript paths never define workspace; ambiguous directories stay separate despite matching project labels', () => {
  const left = session('left', {directory:'', path:'/private/transcripts/a.jsonl'});
  const right = session('right', {directory:'', path:'/private/transcripts/b.jsonl'});
  const model = activeWork(groupConversations([left, right]), true, now);
  assert.equal(model.projects.length, 2);
  assert.ok(model.projects.every(p => p.id.startsWith('unknown:')));
  assert.ok(model.projects.every(p => p.label === 'same-project'));
  assert.ok(model.projects.every(p => !p.label.includes('/private/')));
});

test('snapshot time contributes to ordering while future observations do not promote a project', () => {
  const snapshot = session('snapshot', {agent:'rovo', capture_mode:'snapshot_observation', snapshot_updated_at:new Date(now-30000).toISOString(), last_activity:'2026-11-13T10:00:00Z'});
  const future = session('future', {directory:'/work/future', last_update_at:new Date(now+300000).toISOString(), last_activity:new Date(now+300000).toISOString()});
  const model = activeWork(groupConversations([future, snapshot]), true, now);
  assert.equal(model.projects[0].id, 'workspace:/work/one');
  assert.equal(model.projects[0].conversations[0].latest, now-30000);
  assert.equal(model.projects[1].conversations[0].latest, 0);
});
