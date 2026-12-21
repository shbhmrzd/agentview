import test from 'node:test';
import assert from 'node:assert/strict';
import {failureFollowup} from '../../internal/dashboard/web/failure-followup.mjs';

const parent = {id:'source', agent:'codex', path:'/PRIVATE/session.jsonl', reader_id:'observer', generation:1,
  session_id:'root', capture_mode:'file_observation', status:'watching'};
const child = {...parent, id:'worker', session_id:'PRIVATE_CHILD', path:'/PRIVATE/child.jsonl',
  context:{parent_thread_id:'root'}, parent_evidence:'native parent_thread_id'};
const opt = {includeContent:true, sessions:[parent,child]};
const prompt = {kind:'message.user', captured:true, content:'PRIVATE_PROMPT'};
const answer = {kind:'message.assistant', captured:true, content:'Done.'};
const hook = {kind:'hook.summary', error:true};
function history(rows, session=parent) {
  return {session, events:rows.map((e,i) => ({id:'event-' + i, source:{kind:'jsonl', path:session.path,
    reader_id:'frozen', generation:1, offset:i*100}, ...e}))};
}
const run = (rows, index=1, options=opt) => failureFollowup(history(rows), index, options).items;
function request(id,tool,content) {
  return {id, call_id:id, kind:'tool.requested', correlation_status:'pending', tool, content, captured:true,
    native_type:'response_item:function_call'};
}
function result(e, overrides) {
  return {kind:'tool.result', tool:e.tool, native_type:'response_item:function_call_output', call_id:e.id,
    correlation_status:'paired', captured:true, request:{id:e.id,call_id:e.id}, ...overrides};
}
const launch = {...request('launch','collaboration.spawn_agent','{"message":"PRIVATE_INSTRUCTIONS"}'),
  coordination:{operation:'spawn_agent'}};
const receipt = result(launch,{related_agent_ids:[child.session_id], content:'{"agent_id":"PRIVATE_CHILD"}'});
function check(id, code) {
  const req = request(id,'exec_command','{"cmd":"go test ./..."}');
  return [req, result(req, {failure_ref:code ? 'f'.repeat(32) : undefined, content:JSON.stringify({exit_code:code,output:(code ? 'FAIL' : 'ok') + '  PRIVATE  0.01s'}),
    error:code !== 0, outcome:{status:code ? 'failure' : 'success',
      basis:'recorded_process_exit; not overall task outcome', exit_code:code}})];
}

test('a later Codex launch is a separate step, never proof of a return or recovery', () => {
  const rows = [prompt,...check('run',1),launch,receipt,answer];
  const items = run(rows,2);
  assert.deepEqual(items.map(i => [i.index,i.kind]),[[3,'delegation'],[4,'receipt'],[5,'claim']]);
  assert.equal(items[1].childID,child.id);
  assert.equal(items[2].title,'Claim with incomplete tool evidence');
  assert.doesNotMatch(JSON.stringify(items),/PRIVATE|Done\.|go test/);
  const hidden = failureFollowup(history(rows),2,{sessions:opt.sessions});
  assert.deepEqual(hidden.items.map(i => i.kind),['delegation','receipt']);
  assert.match(hidden.note,/--include-content/);
  assert.doesNotMatch(JSON.stringify(hidden),/childID|PRIVATE|Done\.|go test/);
});

test('receipts with ambiguous or failed launches cannot route to another agent', () => {
  assert.deepEqual(run([prompt,hook,{...launch,tool:'unrelated.spawn_agent'},receipt]),[]);
  for (const change of [{error:true}, {content:'{"agent_id":"wrong"}'}, {clipped:true}]) {
    assert.equal(run([prompt,hook,launch,{...receipt,...change}])[1].childID,undefined);
  }
  const more = {...request('again','followup_task','{"target":"PRIVATE_CHILD"}'),
    coordination:{operation:'followup_task',target:child.session_id}};
  const items = run([prompt,hook,launch,receipt,more]);
  assert.deepEqual(items.map(i => i.kind),['delegation','receipt','delegation']);
  assert.ok(items.every(i => !i.childID));
  assert.equal(run([prompt,hook,launch,receipt],1,{...opt,sessions:[parent,child,{...child,id:'copy'}]})[1].childID,undefined);
  // A reused ID invalidates the pair even outside the task.
  assert.equal(run([prompt,hook,launch,receipt,prompt,receipt]).length,1);
});

test('Claude completed returns stay distinct from asynchronous launch receipts', () => {
  const root = {...parent, agent:'claude'};
  const worker = {...child,agent:'claude',session_id:'root',context:{parent_thread_id:'root',agent_id:'review'},
    path:'/PRIVATE/session/subagents/agent-review.jsonl',parent_evidence:'Claude transcript directory layout'};
  const task = {...launch, native_type:'assistant', tool:'Agent', coordination:{operation:'Agent'}};
  for (const [state, kind] of [['async_launched','receipt'],['completed','return']]) {
    const response = result(task,{native_type:'user',content:'PRIVATE',return_state:state,related_agent_ids:['review']});
    const read = history([prompt,hook,task,response], root);
    const options = {includeContent:true,sessions:[root,worker]};
    const row = failureFollowup(read,1,options).items.at(-1);
    assert.equal(row.kind,kind);
    assert.equal(row.childID,worker.id);
    assert.doesNotMatch(JSON.stringify(row),/PRIVATE/);
    assert.equal(failureFollowup(read,1,{sessions:options.sessions}).items.at(-1).kind,'receipt');
  }
});

test('a completion claim is checked against its own task and its own supported checks', () => {
  const task = [prompt,...check('first',1)];
  const linked = {...answer,preceding_calls:['first']};
  const failed = run([...task,linked,{kind:'turn.ended'},prompt,...check('later',0),answer],2);
  assert.equal(failed.length,1);
  assert.equal(failed[0].kind,'claim');
  assert.equal(failed[0].index,3);
  assert.equal(failed[0].title,'Claim after a failed Go check');
  assert.equal(run([...task,...check('later',0),answer],2)[0].title,'Claim follows a passing Go check');
  assert.equal(run([prompt,{kind:'api.error',error:true},answer])[0].title,'Claim without a recorded check');
  const prior = run([prompt,...check('earlier',0),hook,answer],3)[0];
  assert.equal(prior.title,'Claim without a subsequent check');
  assert.match(prior.detail,/started before this failure/);
  assert.equal(run([...task,{...linked,content:'Not done.'}],2)[0].kind,'reply');
  assert.equal(run([...task,linked],2,{})[0].kind,'reply');
  assert.deepEqual(run([...task,prompt,linked],2),[]);
  for (const change of [{content:'Done?'}, {content:'“Done.”'}, {clipped:true}, {captured:false}])
    assert.deepEqual(run([prompt,hook,{...answer,...change}]),[]);
});

test('an unrelated test success cannot support recovery from the selected failure', () => {
  const narrow = check('later',0);
  narrow[0].content = '{"cmd":"go test ./sample"}';
  const mixed = run([prompt,...check('broad',1),...narrow,answer],2)[0];
  assert.equal(mixed.title,'Claim with mixed check evidence');
  assert.match(mixed.detail,/differ in scope/);
  const other = run([prompt,hook,...narrow,answer])[0];
  assert.equal(other.title,'Claim with separate check evidence');
  assert.match(other.detail,/cannot establish recovery/);
});

test('a claim cannot promote a passing check when retry evidence has a directory or input gap', () => {
  const first = check('first',1);
  first[0].context_cwd = '/one';
  for (const cwd of ['/two', undefined, '/one']) {
    const later = check('later',0);
    later[0].context_cwd = cwd;
    const claim = run([prompt,...first,...later,{...answer,content:'Done. Tests passed.'}],2)[0];
    assert.equal(claim.title, cwd === '/one' ? 'Claim follows a passing Go check' : 'Claim with separate check evidence');
  }
  const later = check('later',0);
  later[0].context_cwd = '/one';
  later[0].input_group = 'a'.repeat(32);
  assert.equal(run([prompt,...first,...later,answer],2)[0].title,'Claim with separate check evidence');
});

test('turn changes, gaps, shared records and unavailable evidence do not bridge tasks', () => {
  for (const kind of ['message.user','agent.message','turn.ended','turn.started','context.compacted','turn.interrupted'])
    assert.deepEqual(run([prompt,hook,{kind},launch,receipt,answer]),[]);
  assert.deepEqual(run([{...prompt,turn_id:'a'},hook,{...launch,turn_id:'b'},receipt]),[]);
  const read = history([prompt,hook,launch,receipt,answer]);
  for (const flag of ['owner_conflict','partial','limited','diagnostics','omitted'])
    assert.deepEqual(failureFollowup({...read,[flag]:true},1,opt).items,[]);
  for (const flag of ['inherited','partial_record','checkpoint_replay'])
    assert.deepEqual(run([prompt,hook,{...launch,[flag]:true},receipt,answer]),[]);
  assert.deepEqual(failureFollowup(read,-1,opt).items,[]);
  assert.deepEqual(failureFollowup(read,0,opt).items,[]);
  const same = history([prompt,hook,answer]);
  same.events[2].source.offset = same.events[1].source.offset;
  assert.deepEqual(failureFollowup(same,1,opt).items,[]);
});
