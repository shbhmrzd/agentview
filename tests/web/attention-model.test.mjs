import {filterEvents} from '../../internal/dashboard/web/helpers.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import {attentionRows, createReviews} from '../../internal/dashboard/web/attention-model.mjs';
import {groupConversations, visibleConversations} from '../../internal/dashboard/web/conversations.mjs';

const source = (id, time, fields = {}) => ({
  id, session_id: id, agent: 'codex', status: 'watching', project: 'shared',
  metrics: {failure_evidence: 1, last_failure_at: time}, ...fields,
});
const early = '2026-12-01T10:00:00Z';
const late = '2026-12-01T11:00:00Z';
const ids = rows => rows.map(row => row.sources.map(s => s.id));

test('positive recorded evidence alone qualifies, even on degraded and unavailable sources', () => {
  const sessions = [
    source('degraded', early, {status: 'degraded', metrics: {failure_evidence: 3, partial: true}}),
    source('unavailable', late, {status: 'unavailable'}),
    source('unknown', late, {metrics: {failure_evidence: 0, unknown_outcomes: 23, partial: true}}),
    source('missing', early, {metrics: undefined}),
    source('interrupted', late, {metrics: {last_turn: 'interrupted'}}),
  ];
  const inventory = groupConversations(sessions);
  assert.deepEqual(ids(attentionRows(inventory, inventory.conversations, true)), [['unavailable'], ['degraded']]);
  assert.deepEqual(attentionRows(inventory, [], false), []);
});

test('a visible conversation includes affected descendants, source filters do not reveal siblings', () => {
  const main = source('main', early, {title: 'Upgrade packages', metrics: {failure_evidence: 0}});
  const child = source('child', early, {context: {parent_thread_id: 'main'}});
  const leaf = source('leaf', late, {context: {parent_thread_id: 'child'}});
  const inventory = groupConversations([main, child, leaf, source('hidden', late)]);
  const visible = visibleConversations(inventory.conversations, 'codex', 'upgrade', 'all');
  const [family] = visible;
  Object.freeze(family.members);
  const rows = attentionRows(inventory, Object.freeze(visible), true);
  assert.deepEqual(rows, [{conversation: family, sources: [leaf, child]}]);
  assert.equal(rows[0].conversation, family);
  assert.equal(rows[0].sources[0], leaf);
  assert.deepEqual(attentionRows(inventory, [child], false), [{conversation: family, sources: [child]}]);
  assert.deepEqual(attentionRows(inventory, [main], false), []);
});

test('provider collisions, duplicate exports, and provisional IDs preserve inventory identity', () => {
  const sessions = [
    source('codex-file', late, {session_id: 'common'}),
    source('second-export', early, {session_id: 'common'}),
    source('claude-file', early, {agent: 'claude', session_id: 'common'}),
    source('common', early, {session_id: ''}),
  ];
  const inventory = groupConversations(sessions);
  for (const grouped of [true, false]) {
    const rows = attentionRows(inventory, grouped ? inventory.conversations : sessions, grouped);
    assert.equal(rows.length, 3);
    assert.deepEqual(ids(rows).sort(), [['claude-file'], ['codex-file', 'second-export'], ['common']]);
    for (const row of rows) {
      for (const member of row.sources) assert.equal(row.conversation, inventory.bySource.get(member.id));
    }
  }
});

test('order by newest recorded failure, preserving precision, placing unknown times last, and breaking ties by ID', () => {
  const sessions = [
    source('undated-b', undefined, {last_activity: late}),
    source('undated-a', 'invalid', {last_activity: early}),
    source('epoch', '1970-01-01T00:00:00Z'),
    source('b', early),
    source('a', '2026-12-01T11:00:00+01:00'),
    source('root', undefined),
    source('child-b', late, {group_id: 'root'}),
    source('child-a', late, {group_id: 'root'}),
    source('child-c', '2026-12-01T11:00:00.000000001Z', {group_id: 'root'}),
    source('after', '2026-12-01T11:00:00.0000001Z'),
  ];
  const expected = [['after'], ['child-c','child-a','child-b','root'], ['a'], ['b'], ['epoch'], ['undated-a'], ['undated-b']];
  for (const order of [sessions, [...sessions].reverse()]) {
    const inventory = groupConversations(order);
    assert.deepEqual(ids(attentionRows(inventory, inventory.conversations, true)), expected);
    assert.deepEqual(ids(attentionRows(inventory, Object.freeze(order), false)), expected);
  }
});

test('large source filters consult the existing index and do not enumerate hidden families', () => {
  const sessions = Array.from({length: 10000}, (_, i) => source('file-' + i, early, {group_id: 'family-' + (i % 100)}));
  const {bySource} = groupConversations(sessions);
  const rows = attentionRows({bySource}, sessions, false);
  assert.equal(rows.length, 100);
  assert.ok(rows.every(row => row.sources.length === 100));
});

test('counted failure preview excludes replays and inherited history while ordinary failures remain searchable', () => {
  const events = [
    {kind:'tool.result', outcome:{status:'failure'}}, {kind:'hook.summary', error:true},
    {kind:'api.error', error:true}, {kind:'tool.result', error:true, inherited:true},
    {kind:'tool.result', error:true, checkpoint_replay:true}, {kind:'subagent.failed', error:true},
    {kind:'tool.result', outcome:{status:'unknown'}},
  ];
  assert.deepEqual(filterEvents(events, 'recorded-failures', ''), events.slice(0,3));
  assert.deepEqual(filterEvents(events, 'failures', ''), events.slice(0,6));
});

test('reviews apply to one version of one source and do not outlive the page', () => {
  const initial = source('child', undefined, {generation:1, reader_id:'reader1', context:{parent_thread_id:'root'}});
  const sibling = source('sibling', late, {context:{parent_thread_id:'root'}});
  const other = source('other', early, {agent:'claude', session_id:'child'});
  function project(reviews, sessions) {
    const inventory = groupConversations(sessions);
    reviews.refresh(sessions);
    return reviews.split(attentionRows(inventory, inventory.conversations, true));
  }
  const reviews = createReviews();
  reviews.mark(initial);
  const both = project(reviews, [{...initial, last_activity:late}, sibling, other]);
  assert.deepEqual(ids(both.reviewed), [['child']]);
  assert.deepEqual(ids(both.pending), [['sibling'], ['other']]);
  assert.deepEqual(ids(project(createReviews(), [initial]).pending), [['child']]);
  reviews.undo(initial);
  assert.deepEqual(ids(project(reviews, [initial]).pending), [['child']]);

  for (const change of [
    {generation:2}, {reader_id:'reader2'}, {snapshot_revision:'another-save'},
    {session_id:'another'}, {metrics:{failure_evidence:2}}, {metrics:{failure_evidence:1, last_failure_at:early}},
  ]) {
    reviews.mark(initial);
    assert.deepEqual(ids(project(reviews, [{...initial, ...change}]).pending), [['child']]);
    assert.deepEqual(ids(project(reviews, [initial]).pending), [['child']]);
  }
  reviews.mark(initial);
  reviews.refresh([]);
  assert.deepEqual(ids(project(reviews, [initial]).pending), [['child']]);
});

test('each review queue sorts by its own most recent affected source', () => {
  const newest = source('child', '2026-12-01T12:00:00Z', {group_id:'family'});
  const second = source('sibling', early, {group_id:'family'});
  const other = source('other', late);
  const inventory = groupConversations([newest, second, other]);
  const rows = attentionRows(inventory, inventory.conversations, true);
  const reviews = createReviews();
  reviews.mark(newest);
  assert.deepEqual(ids(reviews.split(rows).pending), [['other'], ['sibling']]);
  reviews.undo(newest);
  assert.deepEqual(ids(reviews.split(rows).pending), [['child','sibling'], ['other']]);
  reviews.mark(second);
  reviews.mark(other);
  assert.deepEqual(ids(reviews.split(rows).reviewed), [['other'], ['sibling']]);
});

test('an inbox decision follows one exact target, never a sibling, replacement or old local mark', () => {
  const child = source('child', early, {menu_target:'one', group_id:'family'});
  const sibling = source('sibling', late, {menu_target:'two', group_id:'family'});
  const inventory = groupConversations([child, sibling]);
  const rows = attentionRows(inventory, inventory.conversations, true);
  const reviews = createReviews();
  reviews.mark(child);
  assert.deepEqual(ids(reviews.split(rows, {}).reviewed), [['child']]);
  const desktop = {one:false, two:true};
  reviews.refresh([child,sibling], desktop);
  assert.deepEqual(ids(reviews.split(rows, desktop).pending), [['child']]);
  assert.deepEqual(ids(reviews.split(rows, desktop).reviewed), [['sibling']]);
  assert.deepEqual(ids(reviews.split(rows, {}).reviewed), []);
  sibling.menu_target = 'new';
  assert.deepEqual(ids(reviews.split(rows, desktop).reviewed), []);
});

test('triage applies latest-kind and repeated-record filters within families without revealing siblings', async () => {
  const {triageRows, attentionReason} = await import('../../internal/dashboard/web/attention-model.mjs');
  const tool = source('tool', early, {group_id:'family', metrics:{failure_evidence:4, last_failure_kind:'tool.result', last_failure_at:early}});
  const api = source('api', late, {group_id:'family', metrics:{failure_evidence:1, last_failure_kind:'api.error', last_failure_at:late}});
  const unknown = source('unknown', early, {metrics:{failure_evidence:2}});
  const inventory = groupConversations([tool, api, unknown]);
  const rows = attentionRows(inventory, inventory.conversations, true);
  assert.deepEqual(ids(triageRows(rows, {kind:'tool.result', repeated:true})), [['tool']]);
  assert.deepEqual(ids(triageRows(rows, {kind:'api.error', repeated:true})), []);
  assert.deepEqual(ids(triageRows(rows, {kind:'other'})), [['unknown']]);
  const filtered = attentionRows(inventory, [api], false);
  assert.deepEqual(ids(triageRows(filtered, {repeated:true})), []);
  assert.match(attentionReason(tool), /4 recorded failures/);
  assert.match(attentionReason(tool), /may be unrelated/);
  assert.match(attentionReason(api), /One recorded failure/);
  assert.deepEqual(ids(rows), [['api', 'tool'], ['unknown']], 'triage must not mutate the queue projection');
});

test('record-count priority uses source evidence and preserves recent ordering for ties', async () => {
  const {triageRows} = await import('../../internal/dashboard/web/attention-model.mjs');
  const sessions = [
    source('recent', late),
    source('many', early, {metrics:{failure_evidence:5, last_failure_at:early}}),
    source('tie-older', early, {metrics:{failure_evidence:2, last_failure_at:early}}),
    source('tie-newer', late, {metrics:{failure_evidence:2, last_failure_at:late}}),
  ];
  const inventory = groupConversations(sessions);
  const rows = attentionRows(inventory, inventory.conversations, true);
  assert.deepEqual(ids(triageRows(rows, {order:'records'})), [['many'], ['tie-newer'], ['tie-older'], ['recent']]);
  assert.deepEqual(ids(triageRows(rows, {order:'recent', repeated:true})), [['tie-newer'], ['many'], ['tie-older']]);
});

test('global pending source count reflects local and shared review versions without conflating families', () => {
  const one = source('one', early, {group_id:'family'});
  const two = source('two', late, {group_id:'family', menu_target:'two-target'});
  const healthy = source('healthy', late, {metrics:{failure_evidence:0}});
  const reviews = createReviews();
  assert.equal(reviews.pendingCount([one, two, healthy]), 2);
  reviews.mark(one);
  assert.equal(reviews.pendingCount([one, two, healthy]), 1);
  assert.equal(reviews.pendingCount([one, two], {'two-target':true}), 0);
  assert.equal(reviews.pendingCount([{...one, generation:2}, two], {'two-target':true}), 1);
  reviews.undo(one);
  assert.equal(reviews.pendingCount([one, two], {'two-target':false}), 2);
});
