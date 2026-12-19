import test from 'node:test';
import assert from 'node:assert/strict';
import {visibleSessions, prettyContent, age, relatedSessions, resolveTarget, filterEvents, agentForest, linkedChildren, spawnInstruction, toolEvidence, parentFollowupTarget} from '../../internal/dashboard/web/helpers.mjs';

const root = {id:'a',agent:'codex',session_id:'root',group_id:'group',project:'agentview',last_activity:'2026-01-01T12:00:00Z',context:{}};
const child = {id:'b',agent:'codex',session_id:'child',group_id:'group',project:'agentview',last_activity:root.last_activity,context:{parent_thread_id:'root',agent_path:'/root/reviewer',name:'Reviewer'}};
const other = {id:'c',agent:'claude',session_id:'root',group_id:'group',project:'unrelated',last_activity:'2020-01-01T00:00:00Z',context:{}};

test('parent follow-up links require captured answers and unique provider-scoped identities', () => {
  const answer = {answer_hash:'a'.repeat(64)};
  assert.deepEqual(parentFollowupTarget([root,child,other],child,answer), {parent:root,query:{child:'b',answer:answer.answer_hash}});
  assert.match(parentFollowupTarget([root,child],child,{}).reason,/complete captured answer/);
  assert.match(parentFollowupTarget([child,other],child,answer).reason,/not available/);
  assert.match(parentFollowupTarget([root,child,{...root,id:'copy'}],child,answer).reason,/Multiple parent/);
  assert.match(parentFollowupTarget([root,child,{...child,id:'copy'}],child,answer).reason,/multiple sources/);
  assert.match(parentFollowupTarget([root,child],{...child,agent:'copilot'},answer).reason,/Other return formats/);
});

test('Claude follow-up uses a native child agent ID within its owning family, including shared session IDs', () => {
  const answer = {answer_hash:'a'.repeat(64)};
  const parent = {...root, agent:'claude'};
  const reviewer = {...child, agent:'claude', session_id:'root', parent_evidence:'Claude transcript directory layout', context:{agent_id:'reviewer',parent_thread_id:'root'}};
  const sibling = {...reviewer, id:'sibling', context:{...reviewer.context,agent_id:'sibling'}};
  const elsewhere = {...reviewer, id:'elsewhere', context:{...reviewer.context,parent_thread_id:'elsewhere'}};
  assert.deepEqual(parentFollowupTarget([parent,reviewer,sibling,elsewhere],reviewer,answer), {parent,query:{child:reviewer.id,answer:answer.answer_hash}});
  assert.match(parentFollowupTarget([parent,reviewer,{...reviewer,id:'copy'}],reviewer,answer).reason,/multiple sources/);
  assert.match(parentFollowupTarget([parent,{...parent,id:'copy'},reviewer],reviewer,answer).reason,/Multiple parent/);
  assert.match(parentFollowupTarget([parent,reviewer],{...reviewer,context:{parent_thread_id:'root'}},answer).reason,/native child agent ID/);
  assert.match(parentFollowupTarget([parent,reviewer],{...reviewer,parent_evidence:''},answer).reason,/owning parent/);
});

test('filters recent file activity without interpreting process liveness', () => {
  assert.deepEqual(visibleSessions([root,child,other],'all','agentview','1',Date.parse('2026-01-01T12:30:00Z')), [root,child]);
  assert.deepEqual(visibleSessions([root,child,other],'claude','','all'),[other]);
  assert.equal(age('',Date.now()),'unknown');
});
test('relationships preserve provider boundaries, ancestors and cycles', () => {
  assert.deepEqual(relatedSessions([root,child,other],'b').map(x=>x.id),['a','b']);
  const cyclic = {...root,context:{parent_thread_id:'child'}};
  assert.equal(relatedSessions([cyclic,child],'a').length,2);
  assert.equal(resolveTarget([root,child,other],root,'/root/reviewer'),child);
  assert.equal(resolveTarget([root,child,other],child,'/root'),root);
  assert.equal(resolveTarget([root,child,other],root,'reviewer'),child);
  assert.equal(resolveTarget([root,child,{...child,id:'d'}],root,'Reviewer'),null);
  const many = Array.from({length:10000},(_,i)=>({...child,id:`child-${i}`,session_id:`child-${i}`}));
  assert.equal(relatedSessions([root,...many],'a').length,10001);
});
test('tool wrappers become readable without executing or dropping sibling fields', () => {
  assert.equal(prettyContent('[{"type":"input_text","text":"hello\\nworld"}]'),'hello\nworld');
  assert.equal(prettyContent('{"cmd":"go test ./..."}'),'go test ./...');
  assert.match(prettyContent('{"output":"hello","exit_code":1}'),/exit_code/);
  assert.equal(prettyContent('<script>alert(1)</script>'),'<script>alert(1)</script>');
});
test('trace filters include explicit coordination only', () => {
  const entries=[{kind:'message.user',content:'hello'},{kind:'tool.requested',tool:'send_message',coordination:{target:'child'}},{kind:'tool.requested',tool:'shell',content:'send_message child'}];
  assert.equal(filterEvents(entries,'coordination','child').length,1);
  assert.equal(filterEvents(entries,'message.','hello').length,1);
  assert.equal(filterEvents(entries,'all','missing').length,0);
});

test('agent tree nests explicit parents and separates groups, missing or ambiguous parents', () => {
  const grandchild = {...child,id:'d',session_id:'grandchild',context:{parent_thread_id:'child'}};
  const missing = {...child,id:'e',session_id:'orphan',context:{parent_thread_id:'missing'}};
  const forest = agentForest([root,child,grandchild,other,missing]);
  assert.equal(forest.length,3);
  assert.equal(forest[0].children[0].session.id,'b');
  assert.equal(forest[0].children[0].children[0].session.id,'d');
  assert.match(forest[2].note,/Parent not in this view/);
  const duplicate = agentForest([root,{...root,id:'copy'},child]);
  assert.equal(duplicate.length,3);
  assert.match(duplicate[2].note,/Ambiguous parent/);
});

test('agent tree breaks cycles without losing sources', () => {
  const forest = agentForest([{...root,context:{parent_thread_id:'child'}},child]);
  assert.equal(forest.length,1);
  assert.match(forest[0].note,/Cycle/);
  assert.equal(forest[0].children.length,1);
  const self = agentForest([{...root,context:{parent_thread_id:'root'}}]);
  assert.match(self[0].note,/self-parent/);
});

test('spawn paths resolve only among unique recorded children of the spawning parent', () => {
  const reused = {...child,id:'other-child',session_id:'different',context:{...child.context,parent_thread_id:'other-root'}};
  const sessions=[root,child,reused,other];
  assert.deepEqual(linkedChildren(sessions,root,{related_agent_paths:['/root/reviewer']}),[child]);
  assert.deepEqual(linkedChildren(sessions,root,{related_agent_ids:['child']}),[child]);
  assert.deepEqual(linkedChildren(sessions,other,{related_agent_paths:['/root/reviewer']}),[]);
  assert.deepEqual(linkedChildren([...sessions,{...child,id:'duplicate'}],root,{related_agent_paths:['/root/reviewer']}),[]);
  assert.deepEqual(linkedChildren(sessions,{...root,session_id:'missing'},{related_agent_paths:['/root/reviewer']}),[]);
});

test('a spawn result requires one consistent child identity across direct references', () => {
  const sibling = {...child, id:'c', session_id:'sibling', context:{parent_thread_id:'root', agent_path:'/root/sibling'}};
  const family = [root, child, sibling];
  const paired = {related_agent_ids:['child'], related_agent_paths:['/root/reviewer']};
  assert.deepEqual(linkedChildren(family, root, paired), [child]);
  assert.deepEqual(linkedChildren([...family, {...root, id:'copy'}], root, paired), []);
  assert.deepEqual(linkedChildren(family, root, {...paired, related_agent_ids:['sibling']}), []);
  assert.deepEqual(linkedChildren(family, root, {...paired, related_agent_ids:['missing']}), []);
  assert.deepEqual(linkedChildren(family, root, {related_agent_paths:['Reviewer']}), []);
  const claude = {...root, agent:'claude'};
  const sub = {...child, agent:'claude', session_id:'root', context:{parent_thread_id:'root', agent_id:'agent-b'}};
  assert.deepEqual(linkedChildren([claude, sub], claude, {related_agent_ids:['root']}), []);
  assert.deepEqual(linkedChildren([claude, sub], claude, {related_agent_ids:['agent-b']}), [sub]);
});

test('spawn instructions come only from one complete captured request', () => {
  const link = request => ({result:{request, content:'Launch receipt'}});
  const input = {captured:true, content:JSON.stringify({message:'Check the test failure'})};
  assert.equal(spawnInstruction([link(input)]), 'Check the test failure');
  assert.equal(spawnInstruction([link({...input, content:'{"prompt":"Run tests"}'})]), 'Run tests');
  for (const request of [undefined, {...input, captured:false}, {...input, clipped:true}, {...input, content:'invalid'}, {...input, content:'{}'}]) {
    assert.equal(spawnInstruction([link(request)]), '');
  }
  assert.equal(spawnInstruction([]), '');
  assert.equal(spawnInstruction([link(input), link(input)]), '');
});

test('tree reports recorded tool evidence without inferring failures, pending work or success', () => {
  const metrics = {tool_calls:3, tool_results:2, failure_evidence:4, reported_errors:1, unknown_outcomes:1, partial:true};
  assert.deepEqual(toolEvidence(metrics), [
    {label:'3 tool calls'}, {label:'2 results'}, {label:'1 failed tool result', warning:true},
    {label:'1 unknown outcome'}, {label:'Partial coverage', warning:true},
  ]);
  assert.deepEqual(toolEvidence({tool_calls:1, tool_results:0, failure_evidence:1}), [{label:'1 tool call'}, {label:'0 results'}]);
  assert.deepEqual(toolEvidence({}), [{label:'Tool counts unavailable'}]);
});

test('communication paths resolve within a family and never fall back to unrelated families',()=>{
 const otherRoot={...root,id:'other-root',session_id:'other-root',group_id:'other-group'};
 const otherChild={...child,id:'other-child',session_id:'other-child',group_id:'other-group',context:{...child.context,parent_thread_id:'other-root'}};
 assert.equal(resolveTarget([root,child,otherRoot,otherChild],root,'/root/reviewer'),child);
 assert.equal(resolveTarget([root,otherRoot,otherChild],root,'/root/reviewer'),null);
 assert.equal(resolveTarget([root,child,{...child,id:'copy'},otherRoot,otherChild],root,'/root/reviewer'),null);
 assert.equal(resolveTarget([root,child,otherRoot,otherChild],root,'other-child'),otherChild);
});
