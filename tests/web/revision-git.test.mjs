import test from 'node:test';
import assert from 'node:assert/strict';
import {recordedChecks} from '../../internal/dashboard/web/check-evidence.mjs';
import {requestEvidence} from '../../internal/dashboard/web/repeated-work.mjs';
import {gitEvidence} from '../../internal/dashboard/web/revision-git.mjs';

const status = 'git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none';
const oid = '12ab'.repeat(10);
const clean = '# branch.oid ' + oid + '\n# branch.head main\n';
const cwd = '/demo/cart';
const envelope = output => JSON.stringify({exit_code:0,output});
function pair(id, command = status, output = clean, agent = 'codex') {
  const codex = agent === 'codex';
  const common = {tool:codex ? 'exec_command' : 'Bash', captured:true, call_id:id, context_cwd:cwd};
  return [
    {...common, id, kind:'tool.requested', native_type:codex ? 'response_item:function_call' : 'assistant',
      correlation_status:'pending', content:JSON.stringify(codex ? {cmd:command} : {command})},
    {...common, id:id + '-result', kind:'tool.result', native_type:codex ? 'response_item:function_call_output' : 'user',
      correlation_status:'paired', request:{id,call_id:id}, content:codex ? envelope(output) : output,
      outcome:codex ? {status:'success',exit_code:0,basis:'recorded_process_exit; not overall task outcome'} :
        {status:'success',basis:'native_is_error'}},
  ];
}
function run(agent = 'codex') {
  return [...pair('before',status,clean,agent), ...pair('check','go test ./...','ok  cart  0.01s',agent),
    ...pair('after',status,clean,agent)];
}
function inspect(rows, {agent = 'codex', includeContent = true, ...coverage} = {}) {
  const session = {agent, session_id:'s', path:'/log', directory:'/inventory', status:'watching', capture_mode:'file_observation'};
  const events = rows.map((row,i) => ({...row,source:{kind:'jsonl',path:'/log',reader_id:'read',
    generation:1,offset:i*10,...row.source}}));
  const history = {session,events,...coverage};
  const evidence = requestEvidence(events);
  const report = recordedChecks(history,{includeContent,evidence});
  return gitEvidence(history,report,evidence,{includeContent});
}

test('both providers bracket the check with its two paired status observations', () => {
  for (const agent of ['codex','claude']) {
    const {observations,brackets} = inspect(run(agent),{agent});
    assert.deepEqual(observations.map(s => [s.request,s.result,s.oid,s.dirty,s.dir]),
      [[0,1,oid,false,cwd],[4,5,oid,false,cwd]]);
    assert.deepEqual([...brackets],[[2,{before:observations[0],after:observations[1]}]]);
  }
});

test('accepts reordered explicit flags, alternate hash length and a terminal Codex envelope', () => {
  const cmd = 'git --no-optional-locks status -uall --ignore-submodules=none -b --porcelain=v2';
  const rows = pair('git',cmd);
  const sha = 'c'.repeat(64);
  rows[0].tool = rows[1].tool = 'functions.exec_command';
  rows[1].content = 'Process exited with code 0\nOutput:\n# branch.oid ' + sha +
    '\r\n# branch.head main\r\n# branch.upstream origin/main\r\n# branch.ab +1 -0\r\n';
  assert.equal(inspect(rows).observations[0].oid,sha);
});

test('requires one literal, complete status command without scope or output modifiers', () => {
  for (const cmd of ['git status',status + ' --branch',status + ' -- path',status + ' | head',status + ' && true',
    status.replace('--porcelain=v2','--porcelain'),status.replace(' --branch',''),
    status.replace('--untracked-files=all','-uno'),status.replace('--ignore-submodules=none','--ignore-submodules=all')]) {
    assert.deepEqual(inspect(pair('git',cmd)).observations,[],cmd);
  }
});

test('dirty rows and different commits stay attached to their own observations', () => {
  const other = 'd'.repeat(40);
  for (const dirty of ['? private.txt\n','1 .M N... 100644 100644 100644 ' + oid + ' ' + oid + ' cart.go\n']) {
    const rows = run();
    rows[1].content = envelope(clean + dirty);
    rows[5].content = envelope(clean.replace(oid,other));
    const {before,after} = inspect(rows).brackets.get(2);
    assert.deepEqual([before.dirty,before.oid,after.dirty,after.oid],[true,oid,false,other]);
    assert.ok(!JSON.stringify(before).includes('private.txt'));
  }
});

test('malformed, empty, truncated and unsupported status output is unavailable', () => {
  for (const output of ['',clean.replace(oid,'(initial)'),clean.replace(oid,'0'.repeat(40)),clean.replace(oid,'deadbeef'),
    '# branch.oid ' + oid,clean + clean,clean + '# branch.ab +1 -0\n',clean + '? bad\0file',clean + '? ' + 'x'.repeat(65536),
    clean + 'Warning: truncated output',clean + '1 x',clean + '2 x',clean + 'u x',clean + 'unexpected']) {
    assert.deepEqual(inspect(pair('git',status,output)).observations,[],output.slice(-40));
  }
});

test('status must be visible, successful, terminal and uniquely paired to that exact request', () => {
  for (const [i,patch] of [
    [0,{captured:false}],[0,{clipped:true}],[0,{partial_record:true}],[0,{correlation_status:'ambiguous'}],
    [1,{captured:false}],[1,{captured:'false'}],[1,{clipped:true}],[1,{content:{}}],[1,{request:{id:'other',call_id:'git'}}],
    [1,{correlation_status:'pending'}],[1,{native_type:'user'}],[1,{tool:'exec'}],[1,{source:{offset:0}}],
    [1,{outcome:undefined}],[1,{error:true}],[1,{content:JSON.stringify({exit_code:0,session_id:1,output:clean})}],
    [1,{content:'Process running with session ID 1\nOutput:\n' + clean}],
  ]) {
    const rows = pair('git');
    Object.assign(rows[i],patch);
    assert.deepEqual(inspect(rows).observations,[],JSON.stringify(patch));
  }
  const [request,result] = pair('git');
  assert.deepEqual(inspect([request]).observations,[]);
  assert.deepEqual(inspect([request,result,{...result,id:'late'}]).observations,[]);
  const claude = pair('git',status,clean,'claude');
  claude[1].outcome = result.outcome;
  assert.deepEqual(inspect(claude,{agent:'claude'}).observations,[]);
});

test('no evidence outside an opted-in, single, complete read', () => {
  for (const options of [{includeContent:false},{partial:true},{owner_conflict:true},{limited:true},{omitted:2},{diagnostics:1}]) {
    assert.deepEqual(inspect(run(),options),{observations:[],brackets:new Map()});
  }
  for (const patch of [{source:{reader_id:'other'}},{source:{generation:2}},{inherited:true},{checkpoint_replay:true}]) {
    const rows = run();
    Object.assign(rows[3],patch);
    assert.deepEqual(inspect(rows),{observations:[],brackets:new Map()});
  }
});

test('explicit directories override context without falling back to inventory or joining drift', () => {
  const rows = run();
  for (const i of [0,2,4]) rows[i].content = JSON.stringify({...JSON.parse(rows[i].content),workdir:'/explicit'});
  assert.equal(inspect(rows).brackets.get(2).before.dir,'/explicit');
  rows[2].content = JSON.stringify({cmd:'go test ./...',workdir:'/elsewhere'});
  assert.equal(inspect(rows).brackets.size,0);
  for (const context of ['',undefined,'relative','/a/../b','/a//b','/a\nb','/'+'x'.repeat(512)]) {
    const rows = pair('git');
    rows[0].context_cwd = rows[1].context_cwd = context;
    assert.deepEqual(inspect(rows).observations,[]);
  }
  for (const i of [1,3,5]) {
    const rows = run();
    rows[i].context_cwd = '/other';
    assert.equal(inspect(rows).brackets.size,0);
  }
});

test('only adjacent paired tools in strict source order bracket a complete check', () => {
  const [start,finish] = pair('extra','go version','go1.26');
  const rows = run();
  const message = {kind:'message.assistant',id:'note'};
  assert.ok(inspect([...rows.slice(0,2),message,...rows.slice(2)]).brackets.has(3));
  assert.ok(inspect([start,finish,...rows]).brackets.has(4));
  for (const [reason,events] of [
    ['intervening tool',[...rows.slice(0,2),start,finish,...rows.slice(2)]],
    ['overlapping tool',[start,...rows,finish]],
    ['missing return',[start,...rows]],
    ['shared source offset',[...rows,{...start,source:{offset:50}},finish]],
    ['running process',[start,{...finish,outcome:undefined,content:'Process running with session ID 1\nOutput:\n'},...rows]],
    ['session handle',[start,{...finish,content:JSON.stringify({exit_code:0,session_id:1,output:''})},...rows]],
  ]) assert.equal(inspect(events).brackets.size,0,reason);
  for (const [i,patch] of [[2,{source:{offset:10}}],[4,{source:{offset:30}}],[3,{captured:false}],
    [3,{clipped:true}],[3,{outcome:undefined}],[3,{content:JSON.stringify({exit_code:0,session_id:1,output:'ok'})}]]) {
    const rows = run();
    Object.assign(rows[i],patch);
    assert.equal(inspect(rows).brackets.size,0,JSON.stringify(patch));
  }
});
