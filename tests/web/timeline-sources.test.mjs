import test from 'node:test';
import assert from 'node:assert/strict';
import {loadTimeline, timelineManifest, maxTimelineLanes, maxTimelineEvents, maxTimelineBytes}
  from '../../internal/dashboard/web/timeline-sources.mjs';

const opt = {includeContent:true};
function source(id, parent) {
  return {id, agent:'codex', session_id:id, path:'/' + id + '.jsonl', capture_mode:'file_observation',
    reader_id:'observer', generation:4, status:'watching', live_count:0, context:{parent_thread_id:parent},
    parent_evidence:parent ? 'native parent_thread_id' : ''};
}
const root = source('root'), a = source('a','root'), b = source('b','root'), nested = source('c','a');
const message = (id = 'reply') => ({id,kind:'message.assistant',native_type:'response_item:message',
  captured:true,content:'Recorded reply'});
function launch(id, claude = false) {
  const call = 'launch-' + id, tool = claude ? 'Agent' : 'spawn_agent';
  return [
    {kind:'tool.requested', id:call, call_id:call, tool, native_type:claude ? 'assistant' : 'response_item:function_call',
      captured:true, coordination:{operation:tool}, correlation_status:'pending', content:'{"prompt":"Test cart"}'},
    {kind:'tool.result', id:'result-' + id, call_id:call, tool, native_type:claude ? 'user' : 'response_item:function_call_output',
      captured:true, request:{id:call,call_id:call}, correlation_status:'paired', related_agent_ids:[id],
      return_state:claude ? 'completed' : undefined, content:claude ? 'Done' : JSON.stringify({agent_id:id})},
  ];
}
function history(session, rows = [message()]) {
  const events = rows.map((row,i) => ({...row,source:{path:session.path,kind:'jsonl',reader_id:'read-' + session.id,
    generation:1,offset:10*i}}));
  return {session,events};
}
function page(session, rows, patch = {}) {
  const {events} = history(session,rows);
  return {events,page:1,read_at:'2026-10-02',source:events[0].source,...patch};
}
function fixture(parentRows = launch('a'), sessions = [root,a], responses = {}) {
  const requests = [];
  const parent = history(sessions[0],parentRows);
  const controller = new AbortController();
  const api = async (url,signal) => {
    const params = new URL(url,'http://localhost').searchParams;
    const id = params.get('id');
    requests.push([id,params.get('cursor')]);
    assert.equal(signal,controller.signal);
    if (typeof responses[id] === 'function') return responses[id](params);
    return responses[id] || page(sessions.find(s => s.id === id));
  };
  return {requests,controller,parent,run:(inventory = sessions,options = opt) =>
    loadTimeline(api,parent,inventory,controller.signal,options)};
}

test('breadth-first lanes preserve launch order, nested parents and frozen pages regardless of inventory order', async () => {
  const [x,rx] = launch('a'), [y,ry] = launch('b');
  const sessions = [root,b,nested,a];
  const first = page(a,launch('c'),{next_cursor:'more'});
  const second = page(a,[message()],{page:2});
  second.events[0].source.offset = 20;
  const {run,requests} = fixture([x,y,ry,rx],sessions,{a:params => params.has('cursor') ? second : first});
  const progress = [];
  const result = await run(sessions,{...opt,onProgress:n => progress.push(n)});
  assert.deepEqual(result.gaps,[]);
  assert.deepEqual(progress,[1,2,3]);
  assert.deepEqual(result.lanes.map(({history,parent,link}) =>
    [history.session.id,parent,link?.request,link?.result,history.events.length]),[
      ['root',null,undefined,undefined,4],['a',0,0,3,3],['b',0,1,2,1],['c',1,0,1,1]]);
  assert.deepEqual(requests,[['a',null],['a','more'],['b',null],['c',null]]);
  assert.deepEqual(await run([...sessions].reverse()),result);
  const subtree = fixture(launch('c'),[a,nested,root]);
  assert.equal((await subtree.run()).lanes.length,2);
});

test('a Claude layout child can share the parent session ID but needs its own agent ID', async () => {
  const claude = {...root,agent:'claude'};
  const child = {...a,agent:'claude',session_id:'root',path:'/root/subagents/agent-a.jsonl',
    parent_evidence:'Claude transcript directory layout',context:{agent_id:'a',parent_thread_id:'root'}};
  const {run,requests} = fixture(launch('a',true),[claude,child]);
  assert.equal((await run()).lanes[1].link.returnState,'completed');
  assert.equal((await run([claude,{...child,context:{name:'a',parent_thread_id:'root'}}])).lanes.length,1);
  assert.deepEqual(requests,[['a',null]]);
});

test('metadata mode never reads even the root payload, and cancellation aborts the entire collection', async () => {
  const hidden = {get session(){throw Error('private history');}};
  const signal = new AbortController().signal;
  for (const includeContent of [undefined,false,'true']) {
    const result = await loadTimeline(null,hidden,null,signal,{includeContent});
    assert.deepEqual(result.lanes,[]);
    assert.match(result.gaps[0],/include-content/);
  }
  const {controller,run,requests} = fixture([...launch('a'),...launch('b')],[root,a,b],
    {a:() => { controller.abort(); return page(a); }});
  await assert.rejects(run(),{name:'AbortError'});
  await assert.rejects(run(),{name:'AbortError'});
  assert.deepEqual(requests,[['a',null]]);
});

test('no further reads if the root is stale, partial, inherited, forked or otherwise untrusted', async () => {
  const fork = {...root,context:{forked_from_id:'other'}};
  for (const field of [{partial:true},{diagnostics:2},{owner_conflict:true},{limited:true},{omitted:1},
    {session:fork},{session:{...root,live_count:1}},{session:{...root,generation:8}}]) {
    const {parent,requests,run} = fixture();
    Object.assign(parent,field);
    const result = await run();
    assert.deepEqual(result.lanes,[]);
    assert.ok(result.gaps.length);
    assert.deepEqual(requests,[]);
  }
  assert.deepEqual((await fixture(launch('a'),[fork,a]).run()).lanes,[]);
  const {parent,requests,run} = fixture();
  parent.events[0].inherited = true;
  assert.deepEqual((await run()).lanes,[]);
  assert.deepEqual(requests,[]);
});

test('missing ancestors, cycles, non-unique sources, duplicate exports and forks never create child lanes', async () => {
  for (const inventory of [
    [root,a,{...a,id:'copy',path:'/copy'}],[root,a,{...a,session_id:'duplicate',path:'/other'}],
    [root,a,{...source('copy'),path:a.path}],[root,{...a,status:'missing'}],
    [root,{...a,context:{...a.context,forked_from_id:'other'}}],[root,a,{...root,id:'other',path:'/copy'}],
    [source('root','absent'),a],[source('root','a'),a],[root],
  ]) {
    const {run,requests} = fixture(launch('a'),inventory);
    const result = await run();
    assert.ok(result.lanes.length <= 1);
    assert.ok(result.gaps.length);
    assert.deepEqual(requests,[]);
  }
  const {run,requests} = fixture([...launch('a'),...launch('b').map(e => ({...e,call_id:'launch-a'}))],[root,a,b]);
  assert.equal((await run()).lanes.length,1);
  assert.deepEqual(requests,[]);
});

test('invalid child reads are omitted with a gap and cannot hide readable siblings or leak raw errors', async () => {
  for (const response of [
    () => {throw Error('PRIVATE CONTENT');},page(a,undefined,{owner_conflict:true}),
    page(a,undefined,{diagnostic_counts:{malformed:1}}),page(a,[{...message(),inherited:true}]),
    page(a,[message(),message()]),page(a,undefined,{source:page(b).source}),
    params => page(a,undefined,params.has('cursor') ? {page:2,read_at:'changed'} : {next_cursor:'more'}),
  ]) {
    const {run} = fixture([...launch('a'),...launch('b')],[root,a,b],{a:response});
    const result = await run();
    assert.deepEqual(result.lanes.map(l => l.history.session.id),['root','b']);
    assert.ok(result.gaps.length);
    assert.doesNotMatch(result.gaps.join(),/PRIVATE/);
  }
});

test('bounded fan-out caps both retained lanes and attempted reads even when every request fails', async () => {
  const children = Array.from({length:16},(_,i) => source('child-' + i,'root'));
  const rows = children.flatMap(c => launch(c.id));
  const full = fixture(rows,[root,...children]);
  const result = await full.run();
  assert.equal(result.lanes.length,maxTimelineLanes);
  assert.equal(full.requests.length,maxTimelineLanes-1);
  assert.match(result.gaps.at(-1),/omitted/);
  const unavailable = fixture(rows,[root,...children],
    Object.fromEntries(children.map(c => [c.id,() => {throw Error();}])));
  const blocked = await unavailable.run();
  assert.equal(blocked.lanes.length,1);
  assert.equal(unavailable.requests.length,12);
  assert.match(blocked.gaps.at(-1),/omitted/);
});

test('budgets include rejected pages and oversized histories never become partial lanes', async () => {
  const rows = Array.from({length:maxTimelineEvents-4},(_,i) => message('m' + i));
  const {run,requests} = fixture([...rows,...launch('a'),...launch('b')],[root,a,b]);
  const full = await run();
  assert.equal(full.lanes.length,1);
  assert.deepEqual(requests,[]);
  assert.match(full.gaps[0],/limit/);
  const partial = fixture([...rows.slice(1),...launch('a'),...launch('b')],[root,a,b],
    {a:page(a,undefined,{next_cursor:'more'})});
  assert.equal((await partial.run()).lanes.length,1);
  assert.deepEqual(partial.requests,[['a',null]]);
  const oversized = fixture([...rows,...launch('a'),...launch('b'),message('late')]);
  assert.deepEqual((await oversized.run()).lanes,[]);
  const huge = {...message(),content:'あ'.repeat(Math.ceil(maxTimelineBytes/3))};
  assert.deepEqual((await fixture([huge]).run()).lanes,[]);
});

test('the manifest ignores unrelated changes and tracks the full family plus duplicate identities', () => {
  const other = source('unrelated');
  const inventory = [root,a,nested,b,other];
  const key = timelineManifest(inventory,root);
  assert.equal(key,timelineManifest([...inventory].reverse(),'root'));
  assert.equal(key,timelineManifest([root,a,nested,b,{...other,live_count:1}],root));
  for (const change of [{generation:5},{live_count:1},{last_update_at:'now'},{last_activity:'now'},
    {context:{...nested.context,forked_from_id:'fork'}},{parent_evidence:'changed'},{status:'missing'}]) {
    assert.notEqual(key,timelineManifest([root,a,{...nested,...change},b],root));
  }
  for (const extra of [{...other,session_id:'a'},{...other,id:'a'},{...other,path:a.path}])
    assert.notEqual(key,timelineManifest([...inventory,extra],root));
});
