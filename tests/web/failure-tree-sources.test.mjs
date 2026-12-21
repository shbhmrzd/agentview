import test from 'node:test';
import assert from 'node:assert/strict';
import {loadFailureTree, treeFingerprint, maxTreeLanes, maxTreeEvents, maxTreeBytes}
  from '../../internal/dashboard/web/failure-tree-sources.mjs';

const source = (id,parent) => ({id, path:'/' + id + '.jsonl', agent:'codex', session_id:id,
  status:'watching', capture_mode:'file_observation', reader_id:'observer', generation:5,
  parent_evidence:parent && 'native parent_thread_id', context:{parent_thread_id:parent}});
const root = source('root'), a = source('a','root'), b = source('b','root'), c = source('c','a');
const family = [root,a,b,c];
const reply = {kind:'message.assistant',native_type:'response_item:message',captured:true,content:'Review complete'};
function launch(id, claude = false) {
  const tool = claude ? 'Task' : 'spawn_agent', call_id = 'launch-' + id;
  return [
    {kind:'tool.requested',id:call_id,call_id,tool,native_type:claude ? 'assistant' : 'response_item:function_call',
      captured:true,content:'{"prompt":"Check tests"}',coordination:{operation:tool},correlation_status:'pending'},
    {kind:'tool.result',call_id,tool,native_type:claude ? 'user' : 'response_item:function_call_output',
      captured:true,content:claude ? 'Answer' : JSON.stringify({agent_id:id}),request:{id:call_id,call_id},
      correlation_status:'paired',related_agent_ids:[id],return_state:claude ? 'completed' : undefined},
  ];
}
function page(s,rows = [reply],number = 1,more = false) {
  const source = {path:s.path,reader_id:'history-' + s.id,kind:'jsonl',generation:1};
  const events = rows.map((row,i) => ({id:number + '-' + i,...row,source:{...source,offset:number*1000+i}}));
  return {source,page:number,read_at:'2026-02-01',events,next_cursor:more ? String(number+1) : ''};
}

function fixture(sessions = family, pages = {}) {
  const requests = [], progress = [], controller = new AbortController();
  const responses = {root:page(root,[...launch('b'),...launch('a')]),a:page(a,launch('c')),...pages};
  async function api(url,signal) {
    const params = new URL(url,'http://localhost').searchParams;
    const id = params.get('id');
    requests.push([id,params.get('consequences'),params.get('cursor')]);
    assert.equal(signal,controller.signal);
    const response = responses[id];
    if (typeof response === 'function') return response(Number(params.get('cursor') || 1));
    return response || page(sessions.find(s => s.id === id));
  }
  const run = (source = root,options = {}) => loadFailureTree({api,source,sessions,includeContent:true,
    signal:controller.signal,onProgress:n => progress.push(n),...options});
  return {run,requests,controller,progress};
}

test('a worker anchors a verified path to the main agent, including siblings and later frozen pages', async () => {
  const {run,requests,progress} = fixture([...family].reverse(),{
    a:n => n === 1 ? page(a,launch('c'),1,true) : page(a,[reply],2),
  });
  const {lanes,gaps,selected} = await run({...c});
  assert.deepEqual(gaps,[]);
  assert.equal(selected,2);
  assert.deepEqual(lanes.map(l => [l.history.session.id,l.parent,l.link?.request,l.history.events.length]),[
    ['root',null,undefined,4],['a',0,2,3],['c',1,0,1],['b',0,0,1],
  ]);
  assert.deepEqual(requests,[['root','1',null],['a','1',null],['a',null,'2'],['c','1',null],['b','1',null]]);
  assert.deepEqual(progress,[1,2,3,4]);
  const fromRoot = await fixture().run();
  assert.equal(fromRoot.selected,0);
  assert.deepEqual(fromRoot.lanes.map(l => l.history.session.id),['root','b','a','c']);
});

test('a Claude worker can share its parent session ID but cannot supply a parent or guess its receipt', async () => {
  const main = {...root,agent:'claude'};
  const child = {...a,agent:'claude',path:'/root/subagents/agent-a.jsonl',session_id:main.session_id,
    context:{parent_thread_id:main.session_id,agent_id:'a'},parent_evidence:'Claude transcript directory layout'};
  const pages = {root:page(main,launch('a',true)),a:page(child,[{...reply,native_type:'assistant'}])};
  const result = await fixture([child,main],pages).run(child);
  assert.deepEqual(result.gaps,[]);
  assert.equal(result.selected,1);
  assert.equal(result.lanes[1].link.returnState,'completed');
  for (const sessions of [[child],[main,child,{...child,id:'copy',path:'/root/subagents/copy.jsonl'}]]) {
    const missing = await fixture(sessions,pages).run(child);
    assert.equal(missing.selected,-1);
    assert.deepEqual(missing.lanes,[]);
    assert.ok(missing.gaps.length);
  }
});

test('hidden content, unsupported providers and invalid ancestry never initiate a history request', async () => {
  for (const includeContent of [false,undefined,1,'true']) {
    const {run,requests} = fixture();
    const result = await run({get agent(){ throw Error('private'); }},{includeContent});
    assert.match(result.gaps[0],/include-content/);
    assert.deepEqual(requests,[]);
  }
  for (const [selected,sessions] of [
    [{...root,agent:'rovo'},family],[{...c,generation:6},family],[c,[a,b,c]],
    [c,[source('root','c'),a,c]],[c,[root,{...a,status:'missing'},c]],
    [c,[root,{...a,context:{...a.context,forked_from_id:'other'}},c]],
    [c,[root,{...a,parent_evidence:''},c]],[c,[...family,{...a,id:'clone',path:'/copy'}]],
    [c,[...family,{...source('odd'),path:c.path}]],[c,[...family,{...source('odd'),id:root.id}]],
  ]) {
    const {run,requests} = fixture(sessions);
    const result = await run(selected);
    assert.equal(result.selected,-1);
    assert.deepEqual(result.lanes,[]);
    assert.ok(result.gaps.length);
    assert.deepEqual(requests,[]);
  }
});

test('an invalid ancestor receipt or reassignment stops before reading the selected worker or any siblings', async () => {
  const followup = {kind:'tool.requested',tool:'followup_task',captured:true,content:'{"target":"a"}'};
  for (const rows of [[...launch('b'),reply],[...launch('a'),...launch('b'),followup],
    [...launch('b'),...launch('a').map(e => ({...e,clipped:true}))]]) {
    const {run,requests} = fixture(family,{root:page(root,rows)});
    const result = await run(c);
    assert.deepEqual(result.lanes,[]);
    assert.equal(result.selected,-1);
    assert.match(result.gaps.join(),/delegation path/);
    assert.deepEqual(requests,[['root','1',null]]);
  }
  const missing = await fixture([root,b],{root:page(root)}).run();
  assert.equal(missing.lanes.length,1);
  assert.match(missing.gaps.join(),/lack a verified link/);
});

test('a malformed native launch still signals missing coverage without a child source', async () => {
  const [request] = launch('missing');
  const rows = [{...request,tool:'collaboration.spawn_agent',content:'{',coordination:undefined}];
  const {run,requests} = fixture([root],{root:page(root,rows)});
  const result = await run();
  assert.equal(result.lanes.length,1);
  assert.match(result.gaps.join(),/launch request could not be interpreted/);
  assert.deepEqual(requests,[['root','1',null]]);
  const valid = await fixture([root],{root:page(root,launch('missing'))}).run();
  assert.match(valid.gaps.join(),/unique paired receipt/);
});

test('a gap in one branch preserves readable siblings and never exposes raw read errors', async () => {
  for (const invalid of [() => {throw Error('SECRET');},page(b),{...page(a),owner_conflict:true},
    {...page(a),diagnostic_counts:{malformed:1}},page(a,[{...reply,inherited:true}]),
    page(a,[{...reply,checkpoint_replay:true}]),n => page(a,[reply],n,true)]) {
    const {run,requests} = fixture(family,{a:invalid});
    const result = await run();
    assert.deepEqual(result.lanes.map(l => l.history.session.id),['root','b']);
    assert.ok(result.gaps.length);
    assert.doesNotMatch(result.gaps.join(),/SECRET/);
    assert.ok(requests.length <= 27);
    const failure = await fixture(family,{root:invalid}).run();
    assert.equal(failure.selected,-1);
    assert.doesNotMatch(failure.gaps.join(),/SECRET/);
  }
});

test('the selected path takes precedence over a wide fan-out, with bounded failed read attempts', async () => {
  const children = Array.from({length:55},(_,i) => source('worker'+i,'root'));
  const sessions = [root,...children], pages = {root:page(root,children.flatMap(child => launch(child.id)))};
  const full = fixture(sessions,pages);
  const result = await full.run(children.at(-1));
  assert.equal(result.selected,1);
  assert.equal(result.lanes.length,maxTreeLanes);
  assert.equal(full.requests.length,maxTreeLanes);
  assert.match(result.gaps.join(),/omitted/);
  for (const child of children) pages[child.id] = () => { throw Error(); };
  const unavailable = fixture(sessions,pages);
  assert.equal((await unavailable.run()).lanes.length,1);
  assert.equal(unavailable.requests.length,49);
});

test('the aggregate event cap includes the root and rejected histories, without truncating a lane', async () => {
  const children = [a,b,source('d','root')];
  const rows = Array(250).fill(reply);
  const {run,requests} = fixture([root,...children],{
    root:n => page(root,n === 1 ? [...children.flatMap(child => launch(child.id)),...rows.slice(6)] : rows,n,n<20),
    a:n => ({...page(a,rows,n,n<20),diagnostic_counts:{problem:1}}),
  });
  const {lanes,gaps} = await run();
  assert.equal(requests.length*rows.length,maxTreeEvents);
  assert.equal(lanes.length,1);
  assert.equal(lanes[0].history.events.length,5000);
  assert.match(gaps.join(),/limit/);
});

test('UTF-8 byte limit applies on the first root read', async () => {
  const oversized = {...reply,content:'あ'.repeat(Math.ceil(maxTreeBytes/3))};
  const {run,requests} = fixture(family,{root:page(root,[oversized,...launch('a')])});
  const result = await run();
  assert.deepEqual(result.lanes,[]);
  assert.match(result.gaps[0],/32 MiB/);
  assert.equal(requests.length,1);
});

test('cancellation and changed source inventories invalidate pending reads', async () => {
  const cancelled = fixture(family,{a:() => {cancelled.controller.abort(); return page(a);}});
  await assert.rejects(cancelled.run(c),{name:'AbortError'});
  await assert.rejects(cancelled.run(),{name:'AbortError'});
  assert.equal(cancelled.requests.length,2);

  const sessions = [...family];
  const stale = fixture(sessions,{b:() => {sessions.push({...b,id:'copy',path:'/copy'}); return page(b);}});
  const result = await stale.run();
  assert.deepEqual(result.lanes,[]);
  assert.match(result.gaps[0],/changed/);
});

test('the fingerprint watches the entire family and collisions but ignores unrelated activity', () => {
  const other = source('other'), sessions = [...family,other];
  const key = treeFingerprint(c,sessions);
  assert.equal(key,treeFingerprint(c,[{...other,live_count:1},...family].reverse()));
  assert.notEqual(key,treeFingerprint(a,sessions));
  for (const change of [{live_count:1},{generation:7},{menu_target:'new'},{status:'unavailable'}])
    assert.notEqual(key,treeFingerprint(c,[root,a,{...b,...change},c]));
  for (const extra of [{...other,path:a.path},{...other,id:b.id},{...other,session_id:root.session_id}])
    assert.notEqual(key,treeFingerprint(c,[...family,extra]));
});
