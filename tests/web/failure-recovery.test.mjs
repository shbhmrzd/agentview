import test from 'node:test';
import assert from 'node:assert/strict';
import {failureRecovery, failureWindow} from '../../internal/dashboard/web/failure-recovery.mjs';

const ref = '1'.repeat(32), group = 'a'.repeat(32);
const session = {agent:'codex', path:'/test', session_id:'s', capture_mode:'file_observation', status:'watching'};
function call(id, code, input_group = group) {
  const name = 'response_item:function_call';
  const base = {tool:'exec_command', call_id:id};
  return [
    {...base, id, kind:'tool.requested', native_type:name, correlation_status:'pending', input_group},
    {...base, id:id+'-result', kind:'tool.result', native_type:name+'_output', correlation_status:'paired',
      request:{id, call_id:id}, error:code !== 0, failure_ref:id === 'a' ? ref : undefined,
      outcome:{status:code ? 'failure' : 'success', basis:'recorded_process_exit; not overall task outcome', exit_code:code}},
  ];
}

function read(rows, extra = {}) {
  const events = rows.map((e,i) => ({
    id:'entry-'+i, source:{reader_id:'frozen', path:'/test', kind:'jsonl', generation:1, offset:i*10}, ...e,
  }));
  return {session, events, ...extra};
}
const scan = (rows, options) => failureRecovery(read(rows), ref, options);

test('metadata-only matching follows the entire chain through a later regression without reading payloads', () => {
  const history = read([...call('a',1), ...call('x',0,'b'.repeat(32)), ...call('b',1), ...call('c',0), ...call('d',2)]);
  for (const e of history.events) Object.defineProperty(e,'content',{get() { throw Error('Content accessed'); }});
  const report = failureRecovery(history,ref);
  assert.equal(report.index,1);
  assert.equal(report.status,'failed_again');
  assert.deepEqual(report.attempts,[
    {request:0, result:1, outcome:'failure'}, {request:4, result:5, outcome:'failure'},
    {request:6, result:7, outcome:'success'}, {request:8, result:9, outcome:'failure'},
  ]);
  assert.equal(JSON.stringify(report).includes(group),false);
  history.events.splice(-2);
  assert.equal(failureRecovery(history,ref).status,'succeeded');
  history.events.push({...call('e',0)[0],source:{...history.events[0].source, offset:100}});
  const pending = failureRecovery(history,ref);
  assert.equal(pending.status,'uncertain');
  assert.deepEqual(pending.attempts.at(-1),{request:8, result:null, outcome:'unknown'});
});

test('content fallback requires explicit capture and literal complete input. Missing groups cannot bypass comparison', () => {
  const rows = [...call('a',1), ...call('b',0)];
  for (const e of rows) {
    delete e.input_group;
    e.captured = true;
    e.content = '{"cmd":"private"}';
  }
  const check = () => scan(rows,{includeContent:true});
  assert.equal(scan(rows).status,'uncertain');
  assert.equal(check().status,'succeeded');
  assert.equal(JSON.stringify(check()).includes('private'),false);
  rows[2].content = '{"cmd": "private"}';
  assert.equal(check().status,'no_retry');
  rows[2].content = rows[0].content;
  rows[2].clipped = true;
  assert.equal(check().status,'uncertain');
  rows[2].clipped = false;
  rows[0].input_group = group;
  assert.equal(check().status,'uncertain');
  rows[2].input_group = group;
  rows[2].context_cwd = '/elsewhere';
  assert.equal(check().status,'uncertain');
});

test('a result contradicting either request directory prevents recovery even with identical input groups', () => {
  for (const index of [1,3]) {
    const rows = [...call('a',1),...call('b',0)].map(e => ({...e,context_cwd:'/first'}));
    assert.equal(scan(rows,{includeContent:true}).status,'succeeded');
    rows[index].context_cwd = '/second';
    const recovery = scan(rows,{includeContent:true});
    assert.equal(recovery.status,'uncertain');
    assert.match(recovery.detail,/directory/);
    assert.doesNotMatch(JSON.stringify(recovery),/\/first|\/second/);
  }
});

test('nonmatching calls, later prompts, agent messages and turn changes cannot establish recovery', () => {
  const initial = call('a',1), retry = call('b',0);
  assert.equal(scan([...initial,...call('b',0,'9'.repeat(32))]).status,'no_retry');
  assert.equal(scan([...initial,...retry.map(e => ({...e,tool:'other'}))]).status,'no_retry');
  for (const kind of ['message.user','turn.started','turn.interrupted','turn.ended','context.compacted','agent.message']) {
    assert.equal(scan([...initial,{kind},...retry]).status,'no_retry',kind);
    assert.equal(scan([...initial,retry[0],{kind},retry[1]]).status,'uncertain',kind);
    assert.equal(scan([initial[0],{kind},initial[1],...retry]).status,'uncertain',kind);
  }
  const turns = [...initial,...retry].map((e,i) => ({...e,turn_id:i < 2 ? 'first' : 'second'}));
  assert.equal(scan(turns).status,'no_retry');
});

test('the same task window bounds retry, delegation and claim evidence', () => {
  const events = [{kind:'message.user'}, ...call('a',1), ...call('b',0),
    {kind:'message.assistant'}, {kind:'turn.ended'}, ...call('c',0)];
  assert.deepEqual(failureWindow(events,2),{begin:1,end:6});
  const changed = read(events);
  changed.events[6].source.offset = changed.events[4].source.offset;
  changed.events[5].source.offset = changed.events[4].source.offset;
  assert.equal(failureRecovery(changed,ref).status,'uncertain');
});

test('require ordered, complete, unique pairs, even when a conflicting record appears much later', () => {
  const [a,fail] = call('a',1), [b,pass] = call('b',0);
  for (const rows of [
    [a,b,fail,pass], [b,a,fail,pass], [a,fail,pass,b],
    [a,fail,b,pass,{kind:'message.user'},{...b,id:'dup'}],
    [a,fail,b,pass,{...fail,id:'dup',failure_ref:undefined}],
    [a,fail,b,{...pass,request:{id:'other',call_id:'b'}}],
    [a,fail,b,{...pass,tool:'other'}], [a,fail,b,{...pass,native_type:'user'}],
    [a,fail,b,{...pass,error:true}], [a,fail,b,{...pass,outcome:{...pass.outcome,exit_code:1}}],
    [a,fail,b,{...pass,outcome:{status:'unknown'}}], [a,fail,{...b,input_group:'bad'},pass],
    [a,fail,{...b,correlation_status:'ambiguous'},pass], [a,{...fail,request:undefined},b,pass],
    [a,fail,b,{...pass,inherited:true}], [a,fail,b,{...pass,partial_record:true}],
    [a,fail,b,{...pass,checkpoint_replay:true}],
  ]) assert.equal(scan(rows).status,'uncertain');
  const history = read([a,fail,b,pass]);
  history.events[2].source.offset = history.events[1].source.offset;
  assert.equal(failureRecovery(history,ref).status,'uncertain');
  for (const flag of ['diagnostics','limited','omitted','partial']) {
    const report = failureRecovery(read([a,fail,b,pass],{[flag]:1}),ref);
    assert.equal(report.status,'uncertain');
    assert.equal(report.index,1);
  }
});

test('conflicting, missing, inherited or stale references invalidate navigation', () => {
  const base = call('a',1);
  for (const history of [
    read([]), read(base,{owner_conflict:true}), read(base,{session:{...session,status:'unavailable'}}),
    read(base,{session:{...session,session_id:''}}), read(base,{session:{...session,path:'/new'}}),
    read(base,{session:{...session,agent:'unsupported'}}),
    read([...base,{...base[1],id:'another'}]), read([base[0],{...base[1],inherited:true}]),
    read([base[0],{...base[1],failure_ref:'2'.repeat(32)}]), read(call('a',0)),
  ]) {
    const report = failureRecovery(history,ref);
    assert.equal(report.status,'stale');
    assert.equal(report.index,-1);
    assert.deepEqual(report.attempts,[]);
  }
  for (const change of [{generation:2},{reader_id:'later'},{offset:-2},{kind:'snapshot'}]) {
    const history = read(base);
    Object.assign(history.events[1].source, change);
    assert.equal(failureRecovery(history,ref).index,-1);
  }
  assert.equal(failureRecovery(read(base),'invalid').index,-1);
});

test('native Claude failures use the provider error flag. Hook and API records only permit chronology', () => {
  const rows = [...call('a',1),...call('b',0)].map((e,i) => ({...e,tool:'Bash',
    native_type:i%2 ? 'user' : 'assistant', outcome:i%2 ? {status:e.outcome.status,basis:'native_is_error'} : undefined}));
  assert.equal(failureRecovery(read(rows,{session:{...session,agent:'claude'}}),ref).status,'succeeded');
  for (const kind of ['api.error','hook.summary']) {
    const report = scan([{kind,error:true,failure_ref:ref},...call('b',0)]);
    assert.equal(report.status,'not_applicable');
    assert.equal(report.index,0);
    assert.deepEqual(report.attempts,[]);
  }
});
