import test from 'node:test';
import assert from 'node:assert/strict';
import {delegationLinks} from '../../internal/dashboard/web/delegated-verification.mjs';
import {recordedChecks} from '../../internal/dashboard/web/check-evidence.mjs';
import {revisionOrder} from '../../internal/dashboard/web/revision-order.mjs';

const opt = {includeContent:true};
const answer = {id:'answer', kind:'message.assistant', native_type:'response_item:message',
  captured:true, content:'Cart checks complete.\n'};
const ended = {id:'end',kind:'turn.ended',native_type:'event_msg:task_complete'};
function final(author = 'child', recipient = 'parent') {
  return {id:'return', kind:'agent.message', native_type:'response_item:agent_message', captured:true,
    communication:{author,recipient},
    content:'Message Type: FINAL_ANSWER\nTask name: ' + recipient + '\nSender: ' + author + '\nPayload:\n' + answer.content};
}
function fixture(claude = false) {
  const parent = {id:'p', agent:claude ? 'claude' : 'codex', path:'/demo/parent.jsonl', session_id:'parent',
    capture_mode:'file_observation', reader_id:'live', generation:3, status:'watching'};
  const child = claude ? {...parent, id:'c', path:'/demo/parent/subagents/agent-cart.jsonl',
    context:{agent_id:'cart',parent_thread_id:'parent'}, parent_evidence:'Claude transcript directory layout'} :
    {...parent, id:'c', path:'/demo/child.jsonl', session_id:'child', parent_evidence:'native parent_thread_id',
      context:{parent_thread_id:'parent',agent_path:'/root/cart'}};
  function pair(id, tool, content, reply) {
    const call = {id, tool, content, kind:'tool.requested', call_id:id, captured:true, correlation_status:'pending',
      native_type:claude ? 'assistant' : 'response_item:function_call'};
    return [call, {id:id + '-result', kind:'tool.result', call_id:id, tool, captured:true,
      request:{id,call_id:id}, correlation_status:'paired', native_type:claude ? 'user' : call.native_type + '_output', ...reply}];
  }
  const [launch, receipt] = pair('spawn',claude ? 'Task' : 'spawn_agent','{"prompt":"Check cart"}',
    claude ? {content:'Report', related_agent_ids:['cart'],return_state:'completed'} :
      {content:'{"agent_id":"child","task_name":"/root/cart"}',related_agent_ids:['child'],related_agent_paths:['/root/cart']});
  launch.coordination = {operation:launch.tool};
  const success = claude ? {content:'ok  demo/cart  0.053s', outcome:{basis:'native_is_error',status:'success'}} :
    {content:'{"exit_code":0,"output":"ok  demo/cart  0.053s"}',
      outcome:{status:'success', exit_code:0, basis:'recorded_process_exit; not overall task outcome'}};
  const check = pair('test',claude ? 'Bash' : 'exec_command',claude ? '{"command":"go test"}' : '{"cmd":"go test"}',success);
  const edit = pair('patch',claude ? 'Edit' : 'apply_patch','{"file_path":"cart"}',success);
  function history(session, rows) {
    return {session, events:rows.map((e,i) => ({...e, time:session === parent ? '2099-09-01' : '2000-01-01',
      source:{kind:'jsonl',path:session.path,reader_id:'frozen-' + session.id,generation:1,offset:i * 10}}))};
  }
  function reads(pRows,cRows) {
    const p = history(parent,pRows), c = history(child,cRows);
    const [link] = delegationLinks(p,[parent,child],opt).links;
    assert.ok(link);
    return {p, c, link};
  }
  function model(pRows,cRows) {
    const {p,c,link} = reads(pRows,cRows);
    const order = revisionOrder(link,p,c,opt);
    assert.deepEqual(order.gaps,[]);
    return {order, parent:recordedChecks(p,opt), child:recordedChecks(c,opt)};
  }
  return {launch, receipt, check, edit, reads, model};
}

test('a parent operation ends before spawn despite opposite clocks and independent offsets', () => {
  for (const claude of [true,false]) {
    const {launch,receipt,edit,check,model} = fixture(claude);
    const {order,parent,child} = model([...edit,launch,receipt],check);
    const evidence = order.compare(parent.edits[0],child.checks[0]);
    assert.equal(order.launch,2);
    assert.equal(evidence.order,'parent_before');
    assert.deepEqual(evidence.links.map(l => [l.source,l.index]),[['parent',2],['parent',3]]);
  }
});

test('a completed Claude return orders a child edit before a later parent check, never an asynchronous receipt', () => {
  const {launch,receipt,edit,check,model} = fixture(true);
  for (const state of ['completed','async_launched']) {
    const {order,parent,child} = model([launch,{...receipt,return_state:state},...check],edit);
    assert.equal(order.completion,state === 'completed' ? 1 : null);
    assert.equal(order.compare(parent.checks[0],child.edits[0]).order,state === 'completed' ? 'child_before' : 'unknown');
  }
});

test('Codex child result to final answer to exact native return can order a later parent edit', () => {
  const {launch,receipt,edit,check,model} = fixture();
  for (const returned of [final(),final('/root/cart','/root')]) {
    const {order,parent,child} = model([launch,receipt,returned,...edit],[...check,answer,ended]);
    assert.equal(order.completion,2);
    const evidence = order.compare(parent.edits[0],child.checks[0]);
    assert.equal(evidence.order,'child_before');
    assert.deepEqual(evidence.links.map(l => [l.source,l.index]),[['parent',0],['parent',1],['child',2],['parent',2]]);
    assert.doesNotMatch(JSON.stringify(evidence),/Cart checks complete|FINAL_ANSWER|\/root/);
  }
});

test('a Codex check must end strictly before the returned answer, and a return must follow the receipt', () => {
  const {launch,receipt,edit,check,reads,model} = fixture();
  const {link,p,c} = reads([launch,receipt,final(),...edit],[...check,answer]);
  c.events[2].source.offset = c.events[1].source.offset;
  const order = revisionOrder(link,p,c,opt);
  assert.equal(order.compare(recordedChecks(p,opt).edits[0],recordedChecks(c,opt).checks[0]).order,'unknown');
  assert.equal(model([launch,final(),receipt,...edit],[...check,answer]).order.completion,null);
});

test('a launch status, prose, ambiguous answer, malformed endpoint or missing payload gives no completion edge', () => {
  const {launch,receipt,edit,check,model} = fixture();
  const returned = final();
  const attempts = [[],[final('sibling')],[final('child','other')],[final('/root/reviewer','/root')],
    [{...returned,kind:'message.assistant'}],[{...returned,native_type:'event_msg:agent_message'}],
    [{...returned,content:answer.content}],[{...returned,content:returned.content.trim()}],
    [{...returned,content:returned.content.replace('Sender: child','Sender: sibling')}],
    [{...returned,clipped:true}],[{...returned,captured:false}],[returned,{...returned,id:'duplicate'}]];
  for (const rows of attempts) {
    const active = {...receipt,content:'{"agent_id":"child","task_name":"/root/cart","status":"completed"}'};
    const {order,parent,child} = model([launch,active,...rows,...edit],[...check,answer]);
    assert.equal(order.completion,null);
    assert.equal(order.compare(parent.edits[0],child.checks[0]).order,'unknown');
  }
  for (const rows of [[],[{...answer,clipped:true}],[{...answer,captured:false}],[answer,{...answer,id:'again'}],
    [answer,{...answer,id:'new',content:'Additional work.'}]])
    assert.equal(model([launch,receipt,returned,...edit],[...check,...rows]).order.completion,null);
  const idOnly = {...receipt,related_agent_paths:[],content:'{"agent_id":"child"}'};
  assert.equal(model([launch,idOnly,final('/root/cart','/root'),...edit],[...check,answer]).order.completion,null);
});

test('overlap, same-row boundaries, incomplete and stale operations cannot establish order', () => {
  const {launch,receipt,edit,check,model,reads} = fixture(true);
  const [request,result] = edit;
  for (const rows of [[request,launch,result,receipt],[launch,...edit,receipt],[launch,request,receipt,result],[request,launch,receipt]]) {
    const {order,parent,child} = model(rows,check);
    assert.equal(order.compare(parent.edits[0],child.checks[0]).order,'unknown');
  }
  for (const rows of [[...edit,launch,receipt],[launch,receipt,...edit]]) {
    const {link,p,c} = reads(rows,check);
    p.events[2].source.offset = p.events[1].source.offset;
    const order = revisionOrder(link,p,c,opt);
    assert.equal(order.compare(recordedChecks(p,opt).edits[0],recordedChecks(c,opt).checks[0]).order,'unknown');
  }
  const {order,parent,child} = model([...edit,launch,receipt],check);
  for (const changes of [{result:null},{request:3},{start:999},{end:1}])
    assert.equal(order.compare({...parent.edits[0],...changes},child.checks[0]).order,'unknown');
});

test('require complete, matching frozen sources, the same launch pair and explicit content permission', () => {
  const {launch,receipt,edit,check,reads} = fixture();
  for (const change of [
    p => p.session.generation++, (p,c) => c.session.context.parent_thread_id = 'other',
    (p,c) => c.events[0].source.reader_id = 'other', p => p.events.forEach(e => e.source.reader_id = 'different'),
    p => p.events[2].id = 'changed', p => p.events[3].id = 'changed', p => p.events[3].request.id = 'other',
    p => p.events[2].content = '{"resume":"child"}',
    p => p.events[3].clipped = true, p => p.events[3].related_agent_ids[0] = 'other',
    p => p.owner_conflict = true, (p,c) => c.partial = true, (p,c) => c.events[0].inherited = true
  ]) {
    const {p,c,link} = structuredClone(reads([...edit,launch,receipt],check));
    change(p,c);
    const order = revisionOrder(link,p,c,opt);
    assert.ok(order.gaps.length);
    assert.equal(order.compare().order,'unknown');
    assert.equal(order.launch,null);
  }
  const hidden = {get events(){throw Error('metadata read');}};
  assert.equal(revisionOrder(null,hidden,hidden).compare().order,'unknown');
});
