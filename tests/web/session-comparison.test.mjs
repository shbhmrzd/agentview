import assert from 'node:assert/strict';
import test from 'node:test';
import {compareSessions} from '../../internal/dashboard/web/session-comparison.mjs';

function selection(id, events, changes = {}) {
  const path = '/synthetic/' + id;
  const session = {
    id, session_id:'session-' + id, path, agent:'codex', status:'watching',
    capture_mode:'file_observation', generation:3, reader_id:'live',
    context:{model:'model-a', effort:'high'},
    metrics:{partial:false, unsupported_records:0, inherited_records:0,
      usage_basis:'codex_thread_cumulative', usage_at:'2026-01-01T00:00:00Z',
      usage:{input_tokens:80, cached_input_tokens:30, output_tokens:20, total_tokens:100}},
    ...changes,
  };
  const frozen = events.map((e, i) => Object.freeze({
    id:id + '-' + i, source:{kind:'jsonl', path, generation:1, reader_id:'history', offset:i*10}, ...e,
  }));
  return {session, events:frozen, partial:false};
}
const tool = name => ({kind:'tool.requested', tool:name});
const message = {kind:'message.assistant', content:'private answer'};
const usage = (report, name) => report.usage.find(row => row.key === name);
const noDelta = report => assert.ok(report.usage.every(row => row.delta === null && !row.comparable));

test('history indices retain source order and count only supported failure evidence', () => {
  const left = selection('a', [
    message, tool('Read'), {kind:'tool.result', outcome:{status:'unknown'}, content:'error'},
    {kind:'context.compacted'}, tool('Bash'), {kind:'tool.result', outcome:{status:'failure'}},
    {kind:'api.error', error:true}, {kind:'hook.summary', error:true}, {kind:'message.user', error:true},
  ]);
  const right = selection('b', [tool('Read'), message, tool('Edit')], {context:{model:'model-b'}});
  const comparison = compareSessions(left, right);
  assert.deepEqual(comparison.left.tools, [1,4]);
  assert.deepEqual(comparison.left.failures, [5,6,7]);
  assert.deepEqual(comparison.left.compactions, [3]);
  assert.deepEqual(comparison.firstToolDifference, {position:1,left:4,right:2});
  assert.equal(comparison.left.model, 'model-a');
  assert.equal(comparison.left.effort, 'high');
  assert.equal(comparison.right.effort, null);
  assert.equal(comparison.left.usageAt, '2026-01-01T00:00:00Z');
  assert.doesNotMatch(JSON.stringify(comparison), /private answer|synthetic/);
});

test('complete comparable counters keep recorded zeros and never reconstruct missing totals', () => {
  const left = selection('a', [message]), right = selection('b', [message]);
  right.session.metrics.usage = {input_tokens:92, cached_input_tokens:0, output_tokens:0,
    reasoning_output_tokens:-1, cache_write_input_tokens:Number.MAX_SAFE_INTEGER + 1};
  const report = compareSessions(left, right);
  assert.equal(usage(report, 'input_tokens').delta, 12);
  assert.equal(usage(report, 'output_tokens').delta, -20);
  assert.equal(usage(report, 'cached_input_tokens').right, 0);
  assert.equal(usage(report, 'cached_input_tokens').delta, -30);
  for (const key of ['total_tokens', 'reasoning_output_tokens', 'cache_write_input_tokens']) {
    const row = usage(report, key);
    assert.equal(row.right, null);
    assert.equal(row.delta, null);
    assert.equal(row.comparable, false);
  }
});

test('Claude totals compare only to Claude totals, including explicit cache counters', () => {
  const left = selection('a', [message], {agent:'claude'});
  const right = selection('b', [message], {agent:'claude'});
  for (const item of [left,right]) item.session.metrics.usage_basis = 'claude_message_totals';
  left.session.metrics.usage.cache_write_input_tokens = 123;
  right.session.metrics.usage.cache_write_input_tokens = 456;
  const comparison = compareSessions(left, right);
  assert.equal(usage(comparison, 'cache_write_input_tokens').delta, 333);
  assert.equal(usage(comparison, 'total_tokens').delta, 0);
  noDelta(compareSessions(left, selection('c', [message])));
});

test('incompatible or incomplete indexed evidence never supplies a difference', () => {
  const a = selection('a', [message]);
  for (const change of [
    {agent:'claude'}, {capture_mode:'snapshot_observation'}, {status:'indexing'},
    {context:{forked_from_id:'copy'}}, {context:{parent_thread_id:'parent'}},
    {session_id:a.session.session_id}, {id:a.session.id},
  ]) noDelta(compareSessions(a, selection('b', [message], change)));
  for (const change of [
    {usage_basis:'codex_token_count'}, {partial:true}, {unsupported_records:1}, {inherited_records:2},
  ]) {
    const b = selection('b', [message]);
    Object.assign(b.session.metrics, change);
    const comparison = compareSessions(a, b);
    noDelta(comparison);
    assert.equal(usage(comparison, 'input_tokens').right, 80);
    assert.ok(comparison.warnings.length);
  }
  a.session.metrics.usage_basis = 'future';
  const b = selection('b', [message]);
  b.session.metrics.usage_basis = 'future';
  noDelta(compareSessions(a, b));
});

test('a partial sequence has no inferred missing suffix and indexed counters stay separate', () => {
  const a = selection('a', [tool('Read')]), b = selection('b', [tool('Read'), tool('Edit')]);
  assert.deepEqual(compareSessions(a, b).firstToolDifference, {position:1, left:null, right:1});
  const partial = compareSessions({...a, partial:true}, b);
  assert.equal(partial.firstToolDifference, null);
  assert.equal(partial.left.partial, true);
  assert.equal(partial.left.metricsPartial, false);
  assert.equal(usage(partial, 'total_tokens').delta, 0);
  assert.equal(compareSessions(a, selection('b',[tool('')])).firstToolDifference, null);
});

test('missing or mixed reads stay unavailable and never provide event links', () => {
  const a = selection('a', [tool('Read')]), b = selection('b', [tool('Edit')]);
  for (const events of [[], a.events, [...b.events, ...b.events], Array(10001)]) {
    const report = compareSessions(a, {...b, events});
    assert.equal(report.right.available, false);
    assert.equal(report.firstToolDifference, null);
    assert.match(report.warnings.join(' '), /unavailable/);
  }
});

test('snapshot windows are scoped to a revision and identify possible replay', () => {
  const a = selection('a', [tool('Read')]);
  const b = selection('b', [{...tool('Edit'), source:{kind:'snapshot', path:'/synthetic/b', revision:'rev', generation:1, item_index:7}}],
    {agent:'rovo', capture_mode:'snapshot_observation', snapshot_revision:'rev', snapshot_coverage:{omitted_before:3}});
  const comparison = compareSessions(a, b);
  assert.equal(comparison.right.available, true);
  assert.equal(comparison.right.partial, true);
  assert.match(comparison.warnings.join(' '), /Replayed/);
  noDelta(comparison);
  b.session.snapshot_revision = 'new';
  assert.equal(compareSessions(a, b).right.available, false);
});
