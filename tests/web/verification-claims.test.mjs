import test from 'node:test';
import assert from 'node:assert/strict';
import {verificationReport} from '../../internal/dashboard/web/verification.mjs';
import {completionFinding} from '../../internal/dashboard/web/verification-claims.mjs';

const enabled = {includeContent:true};
const prompt = {kind:'message.user', content:'PRIVATE_PROMPT', captured:true};
const answer = {kind:'message.assistant', content:'Done.', captured:true};
const history = (rows, agent='codex') => ({
  session:{agent, session_id:'session', path:'/session', capture_mode:'file_observation', status:'watching'},
  events:rows.map((e,i) => ({
    id:'row-' + i, source:{path:'/session', reader_id:'read', generation:1, kind:'jsonl', offset:10*i},
    ...e,
  })),
});
function finding(input, options=enabled) {
  return completionFinding(input, verificationReport(input, options), options);
}

function pair(id, {exit=0, output='ok  PRIVATE_PACKAGE  0.01s', cmd='go test ./...', edit=false, claude=false}={}) {
  const tool = claude ? 'Bash' : edit ? 'apply_patch' : 'exec_command';
  const native = claude ? 'assistant' : 'response_item:' + (edit ? 'custom_tool_call' : 'function_call');
  return [
    {id, kind:'tool.requested', tool, call_id:id, native_type:native, captured:true, correlation_status:'pending',
      content:edit ? 'PRIVATE_PATCH' : JSON.stringify(claude ? {command:cmd} : {cmd})},
    {id:id+'-result', kind:'tool.result', tool, call_id:id, native_type:claude ? 'user' : native+'_output',
      request:{id,call_id:id}, correlation_status:'paired', captured:true, error:exit !== 0,
      content:claude ? output : JSON.stringify({exit_code:exit,output}),
      outcome:{status:exit ? 'failure' : 'success', ...(claude ? {basis:'native_is_error'} :
        {basis:'recorded_process_exit; not overall task outcome',exit_code:exit})}},
  ];
}

test('only standalone assistant claims after the latest user message qualify', () => {
  for (const content of ['Done.', 'All tests passed.', 'Implementation complete.', 'Done! All tests passed.', 'The task is complete.']) {
    const item = finding(history([prompt,{...answer,content},{kind:'turn.ended'}]));
    assert.equal(item.status,'missing');
    assert.equal(item.tone,'warning');
    assert.deepEqual(item.links.map(l => l.index),[0,1]);
  }
  for (const content of ['Not done.', 'All tests passed?', '“Done.”', 'They said done.', 'Done. Except the tests.', 'Done. No tests passed.', 'Done. All tests passed. Actually not.', 'if all tests passed']) {
    assert.equal(finding(history([prompt,{...answer,content}])),null);
  }
  for (const rows of [[answer], [prompt,answer,prompt], [prompt,answer,...pair('a')],
    [prompt,answer,{kind:'turn.interrupted'}], [prompt,{kind:'turn.ended'},answer],
    [prompt,{kind:'context.compacted'},answer], [prompt,{...answer,kind:'agent.message'}],
    [{...prompt,turn_id:'a'},{...answer,turn_id:'b'}], [prompt,{...answer,content:'still checking'}]]) {
    assert.equal(finding(history(rows)),null);
  }
});

test('a pass in another directory cannot support a blanket claim after a failure', () => {
  for (const agent of ['codex','claude']) {
    const run = (id, context_cwd, exit) => pair(id,{claude:agent==='claude',exit}).map(e => ({...e,context_cwd}));
    const task = [prompt,...run('a','/first',1)];
    const mixed = finding(history([...task,...run('b','/second',0),answer],agent));
    assert.equal(mixed.status,'uncertain');
    assert.match(mixed.title,/separate/);
    assert.doesNotMatch(JSON.stringify(mixed),/\/first|\/second/);
    assert.equal(finding(history([...task,...run('b','/first',0),answer],agent)).status,'passed');
  }
});

test('a prior task cannot provide check evidence for the latest claim', () => {
  const input = history([prompt,...pair('first'),answer,prompt,answer]);
  const item = finding(input);
  assert.equal(item.status,'missing');
  assert.deepEqual(item.links.map(l => l.index),[4,5]);
});

test('claim links point to frozen requests, results and edits, without copying content', () => {
  const input = history([prompt,...pair('ok'),...pair('patch',{edit:true}),answer]);
  const item = finding(input);
  assert.equal(item.status,'edited');
  assert.equal(item.kind,'claim');
  assert.deepEqual(item.links.map(l => l.index),[0,1,2,3,4,5]);
  assert.doesNotMatch(JSON.stringify(item),/PRIVATE_|Done\./);
  assert.equal(finding(history([prompt,...pair('bad',{exit:1}),answer])).status,'failed');
  for (const agent of ['codex','claude']) {
    const result = finding(history([prompt,...pair('ok',{claude:agent==='claude',cmd:'go test -run TestOne ./pkg'}),answer],agent));
    assert.equal(result.status,'passed');
    assert.equal(result.tone,'neutral');
    assert.match(result.detail,/narrow/);
  }
});

test('unsupported, ambiguous or cached evidence cannot support a claim', () => {
  const a = pair('a'), b = pair('b'), edit = pair('change',{edit:true});
  for (const rows of [[a[0]], [edit[0],...a], [edit[0],...a,edit[1]], [...a,edit[0]], [a[0],b[0],a[1],b[1]], [...a,...pair('other',{cmd:'go test ./pkg'})],
    [...a,...pair('patch',{edit:true,exit:1})], [...a,...pair('shell',{cmd:'make test'})],
    pair('cached',{output:'ok  pkg  (cached)'}), pair('empty',{output:'?  pkg  [no test files]'}),
    [a[0],{...a[1],clipped:true}], pair('no-output',{output:''}), pair('conflict',{output:'ok  p  0.01s\nFAIL q [build failed]'})]) {
    assert.equal(finding(history([prompt,...rows,answer])).status,'uncertain');
  }
});

test('metadata, incomplete history and split native blocks suppress claims', () => {
  const input = history([prompt,answer]);
  assert.equal(finding({...input,partial:true}),null);
  for (const flag of [{captured:false},{clipped:true},{partial_record:true},{inherited:true},{checkpoint_replay:true}]) {
    assert.equal(finding(history([prompt,{...answer,...flag}])),null);
  }
  const split = history([prompt,...pair('ok'),answer]);
  split.events.at(-1).source.offset = split.events.at(-2).source.offset;
  assert.equal(finding(split),null);
  for (const e of input.events) Object.defineProperty(e,'content',{get() { throw Error('content read'); }});
  assert.equal(finding(input,{}),null);
});

test('a named runner in the claim must match the recorded runner', () => {
  const rows = [prompt,...pair('a',{cmd:'pytest -q',output:'2 passed in 0.01s'})];
  for (const [content,status] of [['All pytest tests passed.','passed'],['Done. Go tests passed.','uncertain']]) {
    assert.equal(finding(history([...rows,{...answer,content}])).status,status);
  }
});
