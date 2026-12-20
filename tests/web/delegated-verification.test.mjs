import test from 'node:test';
import assert from 'node:assert/strict';
import {delegationLinks, sameDelegation, delegatedChecks} from '../../internal/dashboard/web/delegated-verification.mjs';

const opt = {includeContent:true};
const parent = {id:'parent-file', agent:'codex', path:'/demo/parent.jsonl', session_id:'parent',
  capture_mode:'file_observation', status:'watching', generation:1, reader_id:'live'};
const child = {...parent, id:'child-file', path:'/demo/child.jsonl', session_id:'child',
  parent_evidence:'native parent_thread_id', context:{parent_thread_id:'parent',agent_path:'/root/review'}};
const launch = {kind:'tool.requested', id:'request', call_id:'launch', tool:'collaboration.spawn_agent',
  native_type:'response_item:function_call', correlation_status:'pending', captured:true,
  coordination:{operation:'spawn_agent'}, content:'{"message":"Inspect tests"}'};
function result(request, changes = {}) {
  return {kind:'tool.result', id:request.id + '-result', call_id:request.call_id, tool:request.tool,
    native_type:request.native_type + '_output', correlation_status:'paired', captured:true,
    request:{id:request.id,call_id:request.call_id}, ...changes};
}
const receipt = result(launch, {related_agent_ids:['child'], related_agent_paths:['/root/review'],
  content:'{"agent_id":"child","task_name":"/root/review"}'});
function history(session, rows, options = {}) {
  return {session, events:rows.map((e,i) => ({...e,source:{kind:'jsonl', reader_id:'frozen-' + session.id,
    path:session.path,generation:1,offset:i*20}})), ...options};
}
function resolve(rows = [launch,receipt], sessions = [parent, child], extra) {
  return delegationLinks(history(sessions[0],rows,extra),sessions,opt);
}
function command(id='launch', cmd='pytest', workdir='/project') {
  return {...launch, id, call_id:id, tool:'exec_command', coordination:undefined,
    content:JSON.stringify({cmd,workdir})};
}
function returned(r, code=0, output='2 passed in 0.13s') {
  return result(r,{content:JSON.stringify({exit_code:code,output}),outcome:{status:code ? 'failure' : 'success',
    exit_code:code,basis:'recorded_process_exit; not overall task outcome'}});
}
const indices = item => item.links.map(l => l.index);

test('one direct Codex edge needs an exact ID or task path, and agreement when both are present', () => {
  for (const row of [receipt,
    {...receipt, related_agent_paths:[], content:'{"agent_id":"child"}'},
    {...receipt, related_agent_ids:[], content:'{"task_name":"/root/review"}'}]) {
    const {links,gaps} = resolve([launch,row]);
    assert.deepEqual(gaps, []);
    assert.equal(links.length,1);
    const [link] = links;
    assert.equal(link.child,child);
    assert.equal(link.parent,parent);
    assert.deepEqual([link.request, link.result],[0,1]);
    assert.ok(sameDelegation(link,[child,parent]));
    assert.ok(sameDelegation(link,[{...child,live_count:12},parent,{...child,id:'other',agent:'claude'}]));
  }
  const sibling = {...child,id:'sibling-file',session_id:'sibling',
    context:{parent_thread_id:'parent',agent_path:'/root/sibling'}};
  for (const change of [{related_agent_ids:['sibling'],content:'{"agent_id":"sibling","task_name":"/root/review"}'},
    {content:'{"agent_id":"sibling","agent_id":"child","task_name":"/root/review"}'},
    {content:'{"agent_id":"child","agentId":"sibling","task_name":"/root/review"}'},
    {content:'{"agent_id":"child","task_name":"/root/review","error":"failed"}'},
    {content:'child'}, {related_agent_paths:[]}, {related_agent_ids:[]}, {clipped:true}, {captured:false},
    {error:true}, {outcome:{status:'failure'}}, {native_type:'user'}, {tool:'Agent'}, {correlation_status:'missing'}]) {
    assert.equal(resolve([launch,{...receipt,...change}],[parent,child,sibling]).links.length,0);
  }
});

test('reused call IDs, resumed children and unpaired or partial launch evidence cannot bind checks', () => {
  const again = {...launch,id:'again',call_id:'again'};
  const another = {...receipt,...result(again)};
  for (const rows of [[launch], [launch,receipt,{...launch,id:'other'}], [launch,receipt,{...receipt,id:'late'}],
    [launch,receipt,again,another], [receipt,launch], [{...launch,clipped:true},receipt],
    [{...launch,inherited:true},receipt], [launch,{...receipt,partial_record:true}],
    [launch,{...receipt,checkpoint_replay:true}], [{...launch,tool:'unrelated.spawn_agent'},{...receipt,tool:'unrelated.spawn_agent'}]]) {
    const {links,gaps} = resolve(rows);
    assert.equal(links.length,0);
    assert.ok(gaps.length);
  }
  for (const flag of ['limited','owner_conflict','diagnostics','partial'])
    assert.equal(resolve(undefined,undefined,{[flag]:true}).links.length,0);
  assert.equal(resolve([{...launch,coordination:{operation:'send_message'}},receipt]).links.length,0);
  assert.match(resolve(Array(101).fill(launch)).gaps[0],/100/);
});

test('sameDelegation revalidates both histories against copies, forks, cycles and replacements', () => {
  const [link] = resolve().links;
  for (const sessions of [[parent], [parent,child,{...child,id:'another',status:'unavailable',context:{}}],
    [parent,child,{...parent,id:'another'}], [parent,child,{...child,id:'dup-path',session_id:'other'}],
    [parent,{...child,status:'missing'}], [parent,{...child,generation:2}], [{...parent,reader_id:'new'},child],
    [parent,{...child,parent_evidence:''}], [parent,{...child,context:{...child.context,forked_from_id:'root'}}],
    [parent,{...child,context:{...child.context,parent_thread_id:'sibling'}}],
    [{...parent,context:{parent_thread_id:'child'}},child]]) {
    assert.equal(sameDelegation(link,sessions),false);
  }
  assert.equal(resolve(undefined,[{...parent,context:{parent_thread_id:'child'}},child]).links.length,0);
  assert.equal(resolve(undefined,[{...parent,context:{parent_thread_id:'missing'}},child]).links.length,0);
});

test('Claude layout and native agent identity disambiguate shared session IDs', () => {
  const p = {...parent,agent:'claude'};
  const c = {...child,agent:'claude',session_id:'parent',context:{parent_thread_id:'parent',agent_id:'reviewer'},
    path:'/demo/parent/subagents/agent-reviewer.jsonl',parent_evidence:'Claude transcript directory layout'};
  const task = {...launch,native_type:'assistant',tool:'Task',coordination:{operation:'Task'}};
  const completed = result(task,{native_type:'user',content:'Report',return_state:'completed',related_agent_ids:['reviewer']});
  for (const state of ['async_launched','completed']) {
    const [link] = resolve([task,{...completed,return_state:state}],[p,c]).links;
    assert.ok(sameDelegation(link,[p,c]));
    const check = {...command(),tool:'Bash',native_type:'assistant',content:'{"command":"go test"}'};
    const response = result(check,{native_type:'user',content:'ok  demo/pkg  0.104s',
      outcome:{status:'success',basis:'native_is_error'}});
    assert.equal(delegatedChecks(link,history(c,[check,response]),opt).items[0].status,'passed');
    assert.equal(sameDelegation(link,[p,c,{...c,id:'other'}]),false);
  }
  for (const source of [{...c,path:'/elsewhere/parent/subagents/agent-reviewer.jsonl'},
    {...c,parent_evidence:'native parent_thread_id'}, {...c,context:{parent_thread_id:'parent'}}])
    assert.equal(resolve([task,completed],[p,source]).links.length,0);
  assert.equal(resolve([task,{...completed,return_state:undefined}],[p,c]).links.length,0);
  const resume = {...task,content:'{"resume":"reviewer","prompt":"New work"}'};
  assert.equal(resolve([resume,completed],[p,c]).links.length,0);
  assert.equal(resolve([task,completed,{...resume,id:'new',call_id:'new'}],[p,c]).links.length,0);
});

test('child attempts and edit links stay local even with identical parent call IDs and opposite outcomes', () => {
  const p = command('parent-test');
  const [link] = resolve([p,returned(p,1,'FAILED'),launch,receipt]).links;
  const a = command('parent-test'), b = command('again');
  const edit = {...command('patch'),tool:'apply_patch',native_type:'response_item:custom_tool_call',content:'patch'};
  const {items,gaps} = delegatedChecks(link,history(child,[a,returned(a,1),b,returned(b),edit,returned(edit)]),opt);
  assert.deepEqual(gaps,[]);
  assert.deepEqual(items.map(i=>i.status),['failed','passed']);
  assert.deepEqual(items.map(indices),[[0,1,4,5],[2,3,4,5]]);
  assert.match(items[1].detail,/Child attempt 2 .*pytest.*project/);
  assert.match(items[1].detail,/Parent event 1 requested the same command and directory/);
  assert.match(items[1].detail,/Later edit in child .*success/);
  assert.match(items[1].detail,/cannot verify the parent/);
  assert.ok(items.every(i=>i.kind === 'check' && i.tone !== 'positive'));
});

test('different selectors, directory arguments and unpaired results stay distinct', () => {
  const p = command('p'), narrow = command('n','pytest -k checkout'), diff = command('d','pytest','/other');
  const [link] = resolve([launch,receipt,p,returned(p)]).links;
  const {items} = delegatedChecks(link,history(child,[narrow,returned(narrow),diff]),opt);
  assert.match(items[0].detail,/different command/);
  assert.match(items[1].detail,/different directory/);
  assert.equal(items[1].status,'unknown');
  assert.deepEqual(indices(items[1]),[2]);
  const a = command('a'), b = command('b');
  const overlap = delegatedChecks(link,history(child,[a,b,returned(b),returned(a)]),opt);
  assert.deepEqual(overlap.items.map(i=>i.status),['overlap','overlap']);
  assert.deepEqual(overlap.items.map(indices),[[0,3],[1,2]]);
});

test('metadata mode and partial, stale or conflicting child reads withhold evidence', () => {
  const [link] = resolve().links;
  const c = command();
  const complete = history(child,[c,returned(c)]);
  const mixed = history(child,[c,returned(c)]);
  mixed.events[1].source.reader_id = 'another-read';
  for (const read of [history(child,[]), history(parent,[c,returned(c)]), mixed,
    {...complete,session:{...child,generation:2}}, {...complete,partial:true}, {...complete,owner_conflict:true},
    {...complete,diagnostics:1}, {...complete,limited:true}, history(child,[c,{...returned(c),inherited:true}])]) {
    const {items,gaps} = delegatedChecks(link,read,opt);
    assert.equal(items.length,0);
    assert.ok(gaps.length);
  }
  const hidden = {get events(){throw Error('metadata read');}};
  assert.deepEqual(delegationLinks(hidden,[parent,child]).links,[]);
  assert.deepEqual(delegatedChecks(link,hidden).items,[]);
});

test('contradictory launch states and incomplete second receipts cannot attribute a child', () => {
  for (const fields of [{status:'failed'}, {success:false}, {exit_code:1}, {is_error:true}, {failure:'cancelled'}]) {
    const content = JSON.stringify({agent_id:'child',task_name:'/root/review',...fields});
    assert.equal(resolve([launch,{...receipt,content}]).links.length,0);
  }
  const second = {...launch,id:'second',call_id:'second'};
  for (const refs of [{related_agent_ids:['child']},{related_agent_paths:['/root/review']}]) {
    const clipped = result(second,{...refs,clipped:true});
    assert.equal(resolve([launch,receipt,second,clipped]).links.length,0);
    assert.equal(resolve([second,clipped,launch,receipt]).links.length,0);
  }
  assert.equal(resolve([launch,receipt,second,result(second,{related_agent_ids:['other'],clipped:true})]).links.length,1);
  const unknownRequest = {...second,coordination:undefined};
  assert.equal(resolve([launch,receipt,unknownRequest,result(second,{related_agent_ids:['child']})]).links.length,0);
});

test('delegated checks preserve runner-specific statuses and exact event links', () => {
  const [link] = resolve().links;
  const checks = [
    ['npm test','Test Suites: 1 passed, 1 total\nTests: 2 passed, 2 total'],
    ['mvn test','[INFO] Tests run: 1, Failures: 0, Errors: 0, Skipped: 1'],
    ['./gradlew test','> Task :test UP-TO-DATE'],
    ['gradle test','BUILD SUCCESSFUL in 3s'],
  ].flatMap(([cmd,output],i) => {
    const request = command('test' + i,cmd);
    return [request,returned(request,0,output)];
  });
  const {items} = delegatedChecks(link,history(child,checks),opt);
  assert.deepEqual(items.map(i => i.status),['passed','empty','cached','unknown']);
  assert.deepEqual(items.map(indices),[[0,1],[2,3],[4,5],[6,7]]);
});

test('a parent edit must start strictly after the launch receipt to be labeled later', () => {
  const edit = {...command('patch'),tool:'apply_patch',native_type:'response_item:custom_tool_call',content:'patch'};
  const link = rows => resolve(rows).links[0];
  assert.equal(link([edit,returned(edit),launch,receipt]).laterEdit,null);
  assert.equal(link([launch,edit,receipt,returned(edit)]).laterEdit,null);
  assert.equal(link([launch,receipt,edit,returned(edit,1)]).laterEdit,null);
  const {laterEdit} = link([launch,receipt,edit,returned(edit)]);
  assert.deepEqual([laterEdit.request,laterEdit.result],[2,3]);
});

test('Codex follow-ups and resumes suppress affected launches by ID or task path, even without a result', () => {
  const other = {...child,id:'other-file',session_id:'other',
    context:{parent_thread_id:'parent',agent_path:'/root/other'}};
  const start = {...launch,id:'start',call_id:'start'};
  const response = result(start,{content:'{"agent_id":"other"}',related_agent_ids:['other']});
  const linked = changes => {
    const followup = {...launch,id:'later',call_id:'later',tool:'collaboration.followup_task',
      coordination:undefined, content:'{}',...changes};
    return resolve([launch,receipt,start,response,followup],[parent,child,other]).links.map(l => l.child.session_id);
  };
  for (const changes of [
    {coordination:{operation:'followup_task',target:'child'}},
    {coordination:{operation:'followup_task',target:'/root/review'},clipped:true},
    {tool:'followup_task',content:'{"target":"/root/review","message":"A new task"}'},
    {tool:'resume_agent',content:'{"id":"child"}'},
    {tool:'functions.resume_agent',content:'{"id":"/root/review"}'},
    {tool:'collaboration.resume_agent',content:'{"agent_id":"child"}'},
    {content:'{"target":"review"}'},
  ]) assert.deepEqual(linked(changes),['other']);
  assert.deepEqual(linked({tool:'resume_agent',content:'{"id":"child","id":"other"}'}),[]);
  assert.deepEqual(linked({content:'{"target":"other"}',coordination:{operation:'followup_task',target:'child'}}),[]);
  assert.deepEqual(linked({tool:'resume_agent',clipped:true}),[]);
  assert.deepEqual(linked({tool:'send_message',content:'{"target":"child","message":"resume_agent"}'}),['child','other']);
});
