import {test} from 'node:test';
import assert from 'node:assert/strict';
import {inspectTools, toolCardPreview} from '../../internal/dashboard/web/inspector.mjs';

const a = {id:'a',kind:'tool.requested',call_id:'x'};
const b = {id:'b',kind:'tool.result',call_id:'x',request:a,correlation_status:'paired'};

test('inspector matches a linked request even outside the visible page',()=>{
  assert.deepEqual(inspectTools([a,b]).calls,[{request:a,result:b}]);
  assert.deepEqual(inspectTools([b]).calls,[{request:a,result:b}]);
  const other={...a,id:'other'};
  assert.deepEqual(inspectTools([other,b]).calls,[{request:other},{request:a,result:b}]);
});
test('never infer links from adjacency, replays, ambiguous IDs or other participant lanes',()=>{
  for(const patch of [{participant:'other'},{call_id:'z'},{checkpoint_replay:true},{partial_record:true},
    {correlation_status:'unknown'},{request:null},{request:{...a,partial_record:true}}]) {
    assert.equal(inspectTools([a,{...b,...patch}]).calls.length,2);
  }
  assert.equal(inspectTools([a,b,b]).calls.length,3);
  assert.equal(inspectTools([a,a,b]).calls.length,3);
});

const shell = {...a, captured:true, native_type:'response_item:function_call', tool:'exec_command',
  content:JSON.stringify({cmd:'npm test\nnpm run lint',workdir:'/demo'})};

test('previews use the literal native input and never alter the captured payload', () => {
  const claude = {...shell, native_type:'assistant', tool:'Bash', content:'{"command":"go test ./..."}'};
  assert.deepEqual(toolCardPreview(shell,'codex',true), {kind:'command',label:'npm test ↵ npm run lint'});
  assert.deepEqual(toolCardPreview(claude,'claude',true), {kind:'command',label:'go test ./...'});
  for (const tool of ['Read','Edit','Write','MultiEdit']) {
    const content = JSON.stringify({file_path:'src/cart.ts',content:'private',new_string:'not previewed'});
    assert.deepEqual(toolCardPreview({...claude,tool,content},'claude',true), {kind:'target',label:'src/cart.ts'});
  }
  const patch = {...shell, tool:'apply_patch', native_type:'response_item:custom_tool_call',
    content:'*** Begin Patch\n*** Add File: a\n+*** Delete File: not a header\n*** Update File: b\n@@\n-old\n+new\n*** End Patch'};
  assert.deepEqual(toolCardPreview(patch,'codex',true), {kind:'target',label:'Add File: a (+1 more)'});
  assert.equal(JSON.parse(shell.content).workdir,'/demo');
});

test('unknown providers, duplicates and incomplete inputs keep the original card', () => {
  for (const agent of ['claude','copilot','rovo','unknown']) assert.equal(toolCardPreview(shell,agent,true), undefined);
  for (const consent of [undefined,false,'true']) assert.equal(toolCardPreview(shell,'codex',consent), undefined);
  for (const patch of [{captured:false},{clipped:true},{partial_record:true},{checkpoint_replay:true},
    {inherited:true},{tool:'other'},{content:'{'},{content:'{"cmd":"a","command":"b"}'},
    {content:'{"cmd":"a","cmd":"b"}'},{content:'{"cmd":"a\\u202eb"}'},{content:'{"cmd":["x"]}'}])
    assert.equal(toolCardPreview({...shell,...patch},'codex',true),undefined);
  const long = {...shell,content:JSON.stringify({cmd:'🛒'.repeat(200)})};
  assert.equal(toolCardPreview(long,'codex',true).label,'🛒'.repeat(119)+'…');
});

test('only recorded tool outcomes establish an exit or success label, never arbitrary output', () => {
  const result = {...b,content:'Exit code: 0\nAll tests passed.'};
  const outcome = {basis:'recorded_process_exit; not overall task outcome',exit_code:2,status:'failure'};
  assert.deepEqual(toolCardPreview(result,'codex',true),{kind:'unknown',label:'Outcome unknown'});
  assert.deepEqual(toolCardPreview({...result,outcome},'codex',false),{kind:'failure',label:'Exit 2'});
  assert.equal(toolCardPreview({...result,outcome:{...outcome,status:'success'}},'codex',true).kind,'unknown');
  assert.deepEqual(toolCardPreview({...result,outcome:{status:'success',basis:'native_is_error'}},'claude',true),
    {kind:'success',label:'Tool succeeded'});
});
