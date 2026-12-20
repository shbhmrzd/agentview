import test from 'node:test';
import assert from 'node:assert/strict';
import {revisionReview} from '../../internal/dashboard/web/revision-comparison.mjs';
import {delegationLinks} from '../../internal/dashboard/web/delegated-verification.mjs';

const options = {includeContent:true};
const session = {id:'p', agent:'codex', session_id:'parent', path:'/parent.jsonl', status:'watching',
  capture_mode:'file_observation', reader_id:'live', generation:1, directory:'/project'};
const child = {...session,id:'c',path:'/child.jsonl',session_id:'child',context:{parent_thread_id:'parent'},
  parent_evidence:'native parent_thread_id'};
const cwd = '/project';
const good = 'ok  cart  0.01s';
const testAll = 'go test ./...';
const git = 'git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none';

function tool(id,cmd = testAll,output = good,code = 0,dir = cwd) {
  const name = cmd === 'edit' ? 'apply_patch' : 'exec_command';
  const common = {tool:name,call_id:id,context_cwd:dir,captured:true};
  return [
    {...common,id,kind:'tool.requested',correlation_status:'pending',native_type:'response_item:function_call',
      content:JSON.stringify({cmd})},
    {...common,id:id+'-result',kind:'tool.result',correlation_status:'paired',request:{id,call_id:id},
      native_type:'response_item:function_call_output',content:JSON.stringify({exit_code:code,output}),
      outcome:{basis:'recorded_process_exit; not overall task outcome',status:code ? 'failure' : 'success',exit_code:code}},
  ];
}
function status(id,rev,dirty) {
  return tool(id,git,'# branch.oid '+rev.repeat(40)+'\n# branch.head main\n'+(dirty ? '? x\n' : ''));
}
const run = (id,a,b = a,dirty = false) => [...status(id+'1',a), ...tool(id), ...status(id+'2',b,dirty)];
const edit = tool('edit','edit');
function history(events, source = session) {
  return {session:source,events:events.map((e,i) => ({...e,source:{offset:i*10,reader_id:'read',generation:1,
    path:source.path,kind:'jsonl'}}))};
}
function review(...events) {
  return revisionReview(history(events),null,null,options);
}
function both(before,after,childRows) {
  const [launch,receipt] = tool('spawn');
  launch.tool = receipt.tool = 'spawn_agent';
  launch.coordination = {operation:'spawn_agent'};
  launch.content = '{"message":"Run tests"}';
  receipt.content = '{"agent_id":"child"}';
  receipt.related_agent_ids = ['child'];
  const p = history([...before,launch,receipt,...after]), c = history(childRows,child);
  const [link] = delegationLinks(p,[session,child],options).links;
  return revisionReview(p,c,link,options);
}

test('only a later matching fresh pass resolves a stale check, with every attempt retained', () => {
  const old = [...tool('old'),...edit,...tool('narrow','go test -run Cart ./cart'),
    ...tool('elsewhere',testAll,good,0,'/elsewhere'),...tool('cached',testAll,'ok  cart  (cached)')];
  assert.equal(review(...old).select()[0].recheckedBy,undefined);
  const rows = review(...old,...tool('fresh')).select();
  assert.deepEqual(rows.map(r => [r.attempt,r.outcome,r.relation]),[
    [1,'passed','before-edit'],[2,'cached','after-edit'],[3,'passed','after-edit'],
    [1,'passed','after-edit'],[1,'passed','different-directory'],
  ]);
  assert.equal(rows[0].recheckedBy,3);
  assert.deepEqual(rows[2].links.map(l => l.index),[10,11]);
  assert.equal(review(...old,...tool('fresh'),...tool('fail',testAll,'FAIL',1)).select()[0].recheckedBy,undefined);
});

test('each Git selection requires clean, agreeing observations for a match', () => {
  const model = review(...run('x','a'),...run('y','b'),...run('z','b','c'),...run('w','c','c',true));
  const select = letter => model.select(model.targets.findIndex(t => t.item.oid[0] === letter && !t.item.dirty));
  assert.deepEqual(select('a').map(r => r.relation),['at-revision','different-revision','changed','dirty']);
  assert.deepEqual(select('b').map(r => r.relation),['different-revision','at-revision','changed','dirty']);
  assert.equal(model.select()[0].relation,'dirty-target');
  assert.deepEqual(select('a')[0].links.map(l => l.index),[2,3,0,1,4,5]);
  assert.equal(review(...run('x','a'),...run('y','b')).select()[0].recheckedBy,2);
  assert.equal(review(...status('one','a'),...tool('x')).select()[0].relation,'unobserved');
});

test('overlaps, missing results, unknown directories and older edit boundaries remain distinct', () => {
  const [request,result] = tool('a');
  assert.equal(review(request,...edit,result).select()[0].relation,'order-unknown');
  assert.equal(review(...edit,request).select()[0].relation,'order-unknown');
  assert.equal(review(...edit,...tool('x',testAll,good,0,null)).select()[0].relation,'missing-directory');
  const model = review(...edit,...tool('b','edit'),...tool('x'));
  assert.equal(model.select(1)[0].relation,'later-edit');
  assert.equal(model.select(0)[0].relation,'after-edit');
  assert.deepEqual(model.select(10),[]);
  assert.equal(review(...tool('x')).select()[0].relation,'unobserved');
});

test('native failure, empty, cached and inconclusive results never become passing evidence', () => {
  const rows = review(...edit,...tool('fail',testAll,good,1),...tool('empty',testAll,'?  cart  [no test files]'),
    ...tool('cached',testAll,'ok  cart  (cached)'),...tool('unknown',testAll,'done')).select();
  assert.deepEqual(rows.map(r => r.outcome),['failed','empty','cached','unknown']);
  assert.ok(rows.every(r => !r.recheckedBy));
});

test('partial, untrusted or disabled history cannot leak into a comparison', () => {
  for (const changes of [{partial:true},{limited:true},{owner_conflict:true},{omitted:1},{diagnostics:1},
    {session:{...session,session_id:''}}]) {
    const model = revisionReview({...history([...edit,...run('x','a')]),...changes},null,null,options);
    assert.ok(model.gaps.length);
    assert.deepEqual(model.targets,[]);
    assert.deepEqual(model.select(),[]);
  }
  const hidden = {get events(){throw Error('must not inspect');}};
  assert.deepEqual(revisionReview(hidden).select(),[]);
  assert.deepEqual(revisionReview(hidden,hidden,null,options).select(),[]);
});

test('identical directories, identifiers and commit text never join evidence across agents', () => {
  const model = both(run('same','a'),[],run('same','a'));
  assert.deepEqual(model.gaps,[]);
  const rows = model.select();
  assert.deepEqual(rows.map(r => [r.source,r.attempt,r.relation]),[
    ['parent',1,'at-revision'], ['child',1,'other-agent']]);
  assert.ok(rows[1].links.every(l => l.source === 'child'));
  assert.equal(model.select(2)[0].relation,'other-agent');
});

test('the direction of the launch edge follows the selected agent and cannot resolve a parent rerun', () => {
  const rows = both([...tool('passing'),...edit],[],tool('passing')).select();
  assert.deepEqual(rows.map(r => r.relation),['before-edit','after-edit']);
  assert.equal(rows[0].recheckedBy,undefined);
  assert.deepEqual(rows[1].links.map(l => l.source),['child','child','parent','parent']);
  assert.equal(both([],edit,tool('x')).select()[0].relation,'order-unknown');
  assert.equal(both(tool('x'),[],edit).select()[0].relation,'before-edit');
  assert.equal(both([],tool('x'),edit).select()[0].relation,'order-unknown');
});

test('implicit and explicit directory requests share the same overlap guard', () => {
  const [a,ra] = tool('a'), [b,rb] = tool('b');
  b.content = JSON.stringify({cmd:testAll,workdir:cwd});
  const rows = review(...tool('old'),...edit,a,b,rb,ra).select();
  assert.equal(rows[0].recheckedBy,undefined);
  assert.deepEqual(rows.map(r => r.relation),['before-edit','order-unknown','order-unknown']);
  const [c,rc] = tool('c',testAll,good,0,'/another');
  assert.equal(review(...edit,a,c,rc,ra).select()[0].relation,'after-edit');
});

test('a changed or dirty status prevents resolution even when selecting the edit', () => {
  for (const attempt of [run('run','a','b'),run('run','a','a',true)]) {
    const model = review(...tool('old'),...edit,...attempt);
    const rows = model.select(model.targets.findIndex(t => t.kind === 'edit'));
    assert.equal(rows[1].relation,'after-edit');
    assert.equal(rows[0].recheckedBy,undefined);
  }
});

test('a shared result offset cannot establish the most recent edit', () => {
  const [first,a] = edit, [second,b] = tool('e2','edit');
  const h = history([...tool('old'),first,second,a,b,...tool('rerun')]);
  h.events[5].source.offset = h.events[4].source.offset;
  const model = revisionReview(h,null,null,options);
  for (const i of [0,1]) {
    const rows = model.select(i);
    assert.equal(rows[0].recheckedBy,undefined);
    assert.equal(rows[1].relation,'order-unknown');
  }
});

test('truncation or contradictory metadata cannot establish a clean status or test match', () => {
  for (const index of [1,3,5]) {
    const rows = run('run','a');
    rows[index].content = JSON.stringify({...JSON.parse(rows[index].content),truncated:true,metadata:{exit_code:1}});
    const [row] = review(...rows).select();
    assert.equal(row.pair,undefined);
    if (index === 3) assert.equal(row.outcome,'unknown');
  }
});
