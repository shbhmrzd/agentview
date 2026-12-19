import test from 'node:test';
import assert from 'node:assert/strict';
import {replayPrefix, maxSteps} from '../../internal/dashboard/web/coordination-replay.mjs';

const parent = {id:'p',agent:'codex',session_id:'root',status:'watching'};
const child = {id:'c',agent:'codex',session_id:'child',context:{parent_thread_id:'root'},status:'watching'};
const call = (id,op='spawn_agent') => ({id:'req'+id,kind:'tool.requested',call_id:id,coordination:{operation:op}});
const result = (id,fields={}) => ({id:'res'+id,kind:'tool.result',call_id:id,correlation_status:'paired',
  request:call(id),related_agent_ids:['child'],...fields});
const reply = ids => ({id:'reply',kind:'message.assistant',preceding_calls:ids});
const replay = (events,n=events.length,sources=[parent,child]) => replayPrefix(parent,sources,events,n);

test('only revealed source records can supply launch and return evidence',() => {
  const events = [call('a'),{...result('a'),content:'FUTURE'},reply(['a'])];
  const first = replay(events,1);
  // The slider can advertise the full length, while the revealed records
  // and their relationships must agree with a real prefix-only source.
  assert.equal(first.limit,3);
  assert.deepEqual(first.rows,replay(events.slice(0,1)).rows);
  assert.equal(JSON.stringify(first).includes('FUTURE'),false);
  const shown = replay(events,2);
  assert.equal(shown.rows[1].title,'Launch receipt');
  assert.equal(shown.rows[1].child,child);
  assert.deepEqual(shown.rows[1].links.map(l => l.index),[0]);
  assert.deepEqual(replay(events).rows[1].links.map(l => l.index),[0,2]);
  assert.equal(replay([call('a','Agent'),result('a',{return_state:'completed'})]).rows[1].title,'Recorded agent return');
  assert.equal(replay([call('a','Task'),result('a',{return_state:'async_launched'})]).rows[1].title,'Launch receipt');
});

test('two requests can lead to one reply without ordering by the clock or inventory',() => {
  const events = [{...call('a'),time:'2026-02-10'},call('b'),result('b'),{...result('a'),time:'2026-01-01'},reply(['b','a'])];
  const view = replay(events);
  assert.deepEqual(view,replay(events,events.length,[child,parent]));
  assert.equal(view.matched,2);
  assert.deepEqual(view.rows[4].links.map(l => l.index),[3,2]);
  assert.equal(view.rows[0].links[0].index,3);
  assert.equal(view.rows[1].links[0].index,2);
});

test('later duplicates invalidate the current link, without altering replay of an earlier prefix',() => {
  const events = [call('a'),result('a'),call('a')];
  assert.equal(replay(events,2).matched,1);
  assert.equal(replay(events).matched,0);
  assert.equal(replay([call('a'),result('a'),result('a')]).matched,0);
  assert.equal(replay([result('a'),call('a')]).matched,0);
  assert.equal(replay([{...call('a'),inherited:true},result('a')]).matched,0);
  assert.equal(replay([call('a'),result('a',{partial_record:true})]).matched,0);
});

test('fork, missing, cycle and duplicate evidence cannot produce a child link',() => {
  for (const sources of [[parent],[parent,child,{...child,id:'duplicate'}],[parent,child,{...parent,id:'second'}],
    [parent,{...child,context:{...child.context,forked_from_id:'fork'}}],
    [{...parent,context:{parent_thread_id:'child'}},child],[parent,{...child,status:'missing'}]]) {
    const view = replayPrefix(sources[0],sources,[call('a'),result('a')],2);
    assert.equal(view.rows[1].child,null);
  }
});

test('control requests and message records cannot establish a cancellation or confirmed delivery',() => {
  const events = [call('a','wait_agent'),call('b','interrupt_agent'),result('b'),call('c','send_input'),
    {kind:'agent.message',communication:{author:'child'}},result('a',{error:true})];
  const {rows} = replay(events);
  assert.deepEqual(rows.map(r => r.title),['Wait request','Interrupt request','Tool result','Input request','Recorded agent message','Failed result']);
  assert.equal(rows[2].links[1].label,'Next in source');
  assert.match(rows[4].note,/cannot establish delivery/);
  assert.equal(rows[2].child,undefined);
});

test('bounded prefixes and explicit omissions',() => {
  const events = Array(maxSteps+10).fill({kind:'context.compacted'});
  assert.equal(replay(events,maxSteps).omitted,10);
  assert.throws(() => replay(events));
  assert.throws(() => replay(events,-1));
});
