import assert from 'node:assert/strict';
import test from 'node:test';
import {workerUsage} from '../../internal/dashboard/web/helpers.mjs';

test('Codex cumulative counts are never added, reduced by a parent, or billed as a worker delta', () => {
  const metrics = {usage_basis:'codex_thread_cumulative', usage:{
    total_tokens:120,input_tokens:100,cached_input_tokens:85,output_tokens:20,reasoning_output_tokens:7,
  }};
  for (const context of [{parent_thread_id:'missing'}, {history_start_ordinal:0}, {forked_from_id:'parent'},
    {agent_path:'/root/reviewer'}, {subagent_kind:'guardian'}]) {
    const u = workerUsage({agent:'codex',context,metrics});
    assert.equal(u.total,120);
    assert.deepEqual(u.counters.map(([,n]) => n),[100,85,7,20]);
    assert.equal(u.inherited,true);
    assert.equal(u.estimate,null);
  }
  assert.equal(workerUsage({agent:'codex',context:{agent_path:'/root'},metrics}).inherited,false);
  assert.equal(workerUsage({agent:'codex',metrics:{...metrics,inherited_records:3}}).inherited,true);
});

test('Claude message totals require a reported total; missing counts and estimates stay unavailable', () => {
  const metrics = {usage_basis:'claude_message_totals', usage:{
    input_tokens:4,cached_input_tokens:0,cache_write_input_tokens:600,output_tokens:9,
  }};
  const u = workerUsage({agent:'claude',metrics});
  assert.equal(u.available,true);
  assert.equal(u.total,null);
  assert.equal(u.estimate,null);
  assert.deepEqual(u.counters,[['Input',4],['Cache read',0],['Cache write',600],['Output',9]]);
  for (const cost of [0,0.00001,1.5]) {
    const report = workerUsage({agent:'claude',metrics:{reported_stats:{estimated_cost_usd:cost}}});
    assert.equal(report.available,false);
    assert.equal(report.estimate,cost);
  }
});

test('duplicate native IDs keep source-local reports, including zero and unavailable counts', () => {
  const sessions = [0,12,undefined,-1,Number.MAX_SAFE_INTEGER+1].map((total_tokens,i) =>
    ({id:`s${i}`,agent:'codex',session_id:'same',metrics:{usage:{total_tokens}}}));
  assert.deepEqual(sessions.map(s => workerUsage(s).total),[0,12,null,null,null]);
  assert.equal(workerUsage({agent:'claude',metrics:{reported_stats:{estimated_cost_usd:-1}}}).estimate,null);
  assert.equal(workerUsage({agent:'copilot'}),null);
});
