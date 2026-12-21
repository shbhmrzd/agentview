import test from 'node:test';
import assert from 'node:assert/strict';
import {delegationLinks} from '../../internal/dashboard/web/delegated-verification.mjs';
import {analyzeFailureTree} from '../../internal/dashboard/web/failure-tree-analysis.mjs';

const enabled = {includeContent:true};
const prompt = {kind:'message.user',captured:true,content:'PRIVATE task'};
const reply = (content = 'Done.') => ({kind:'message.assistant',captured:true,content,native_type:'response_item:message'});
const ended = {kind:'turn.ended'};
const ref = n => n.toString(16).padStart(32,'0');
const hash = 'a'.repeat(64);
function call(tool, id, args, output, claude) {
  const both = {tool,call_id:id,captured:true};
  return [
    {...both,kind:'tool.requested',id,content:JSON.stringify(args),correlation_status:'pending',
      native_type:claude ? 'assistant' : 'response_item:function_call'},
    {...both,kind:'tool.result',request:{id,call_id:id},correlation_status:'paired',
      native_type:claude ? 'user' : 'response_item:function_call_output',...output},
  ];
}
function launch(child, state) {
  const tool = state ? 'Agent' : 'spawn_agent';
  const rows = call(tool,'launch-'+child,{message:'PRIVATE instructions'},
    {content:state ? 'PRIVATE' : JSON.stringify({agent_id:child}),related_agent_ids:[child],
      return_state:state,return_hash:state === 'completed' ? hash : undefined},state);
  rows[0].coordination = {operation:tool};
  return rows;
}
function run(n = 1, exit = 1, claude = false) {
  const args = claude ? {command:'go test ./...'} : {cmd:'go test ./...'};
  const detail = claude ? {basis:'native_is_error'} :
    {basis:'recorded_process_exit; not overall task outcome',exit_code:exit};
  return call(claude ? 'Bash' : 'exec_command','run'+n,args,{content:'PRIVATE result',
    failure_ref:exit ? ref(n) : undefined,error:!!exit,outcome:{...detail,status:exit ? 'failure' : 'success'}},claude);
}
function returned(author, recipient = 'root', answer = 'PRIVATE answer') {
  return {kind:'agent.message',native_type:'response_item:agent_message',captured:true,communication:{author,recipient},
    content:'Message Type: FINAL_ANSWER\nTask name: ' + recipient + '\nSender: ' + author + '\nPayload:\n' + answer};
}
function history(id, parent, rows, claude = false) {
  const session = {id,agent:claude ? 'claude' : 'codex',session_id:claude ? 'root' : id,
    path:(claude && parent ? '/root/subagents/agent-' : '/')+id+'.jsonl',capture_mode:'file_observation',
    reader_id:'live',generation:1,status:'watching',
    context:parent ? {parent_thread_id:parent,agent_id:claude ? id : undefined} : {},
    parent_evidence:parent ? (claude ? 'Claude transcript directory layout' : 'native parent_thread_id') : undefined};
  return {session,events:rows.map((row,i) => ({...row,id:row.id || 'event-'+i,time:parent ? '2099-01-01' : '2000-01-01',
    source:{kind:'jsonl',reader_id:'frozen',generation:2,path:session.path,offset:i*10}}))};
}
function family(...histories) {
  const sessions = histories.map(h => h.session);
  return {selected:0,gaps:[],lanes:histories.map((history,i) => {
    if (!i) return {history,parent:null,link:null};
    const parent = sessions.findIndex(s => s.id === history.session.context.parent_thread_id);
    const link = delegationLinks(histories[parent],sessions,enabled).links.find(l => l.child.id === history.session.id);
    assert.ok(link);
    return {history,parent,link};
  })};
}
const read = tree => analyzeFailureTree(tree,enabled);
function pair(parent = [returned('child'),reply('All tests passed.')], child = [...run(),reply('PRIVATE answer')]) {
  return family(history('root',null,[prompt,...launch('child'),...parent]),
    history('child','root',[prompt,...child]));
}

test('a grandchild failure reaches the main claim only through a verified return at every depth', () => {
  const tree = family(
    history('root',null,[prompt,...launch('worker'),...launch('sibling'),returned('sibling'),
      returned('worker'),...run(1,0),reply('All Go tests passed.'),ended,prompt,reply('Unrelated')]),
    history('worker','root',[prompt,...launch('leaf'),returned('leaf','worker'),reply('PRIVATE answer'),ended]),
    history('sibling','root',[prompt,...run(1,0),reply('PRIVATE answer')]),
    history('leaf','worker',[prompt,...run(),reply('PRIVATE answer')]));
  const before = structuredClone(tree);
  const {findings,gaps} = read(tree);
  assert.deepEqual(gaps,[]);
  assert.equal(findings.length,1);
  const [item] = findings;
  assert.equal(item.tone,'danger');
  assert.equal(item.recovery.status,'no_retry');
  assert.deepEqual(item.hops.map(h => h.conflict),[false,true]);
  assert.equal(item.lane,3);
  assert.equal(item.index,2);
  assert.deepEqual(item.hops.map(h => [h.child,h.parent,h.request,h.result,h.answer,h.completion,h.claim,h.ordered]),[
    [3,1,1,2,3,3,undefined,true],[1,0,1,2,4,6,9,true],
  ]);
  assert.doesNotMatch(JSON.stringify(findings),/PRIVATE|\.jsonl|All Go|go test|2099|sibling|worker/);
  assert.deepEqual(tree,before);
  tree.lanes[1].history.events[3].content += ' ';
  const [unlinked] = read(tree).findings;
  assert.equal(unlinked.tone,'warning');
  assert.equal(unlinked.hops[1].ordered,false);
  assert.equal(unlinked.hops[1].claim,9);
});

test('a receipt or unverified return cannot order a claim against a child failure', () => {
  const {findings:[unverified]} = read(pair([reply()]));
  assert.equal(unverified.title,'Claim order unverified');
  assert.equal(unverified.hops[0].claim,3);
  assert.equal(unverified.hops[0].completion,null);
  for (const end of [[returned('child','root','Different answer'),reply()],
    [returned('child'),returned('child'),reply()], [{...returned('child'),clipped:true},reply()],
    [reply(),returned('child')], [returned('child'),{...reply(),clipped:true}],
    [returned('child'),{...reply(),error:true}], [returned('child'),{...reply(),native_type:'wrong'}],
    [returned('child'),reply('All pytest tests passed.')], [returned('child'),reply('Done?')]]) {
    assert.equal(read(pair(end)).findings[0].tone,'warning');
  }
});

test('claims must share the launch task and failures must precede the final answer within one task', () => {
  for (const boundary of [prompt,ended,{kind:'context.compacted'},{kind:'turn.interrupted'},
    {kind:'turn.started'},{kind:'agent.message'}]) {
    for (const parent of [[boundary,returned('child'),reply()], [returned('child'),boundary,reply()]]) {
      const [item] = read(pair(parent)).findings;
      assert.equal(item.tone,'warning');
      assert.equal(item.hops[0].claim,undefined);
    }
    const [item] = read(pair(undefined,[...run(),boundary,reply('PRIVATE answer')])).findings;
    assert.equal(item.tone,'warning');
    assert.equal(item.hops[0].ordered,false);
  }
  const tree = pair();
  tree.lanes[1].history.events[3].source.offset = 20;
  assert.equal(read(tree).findings[0].tone,'warning');
  const turns = pair();
  turns.lanes[0].history.events[0].turn_id = 'first';
  turns.lanes[0].history.events[4].turn_id = 'second';
  assert.equal(read(turns).findings[0].tone,'warning');
});

test('Claude requires the unique final answer digest, not simply the completed status', () => {
  for (const state of ['completed','async_launched']) {
    const tree = family(history('root',null,[prompt,...launch('child',state),{...reply(),native_type:'assistant'}],true),
      history('child','root',[prompt,...run(1,1,true),{...reply('PRIVATE'),native_type:'assistant',answer_hash:hash}],true));
    const [item] = read(tree).findings;
    assert.equal(item.tone,state === 'completed' ? 'danger' : 'warning');
    assert.equal(item.hops[0].completion,state === 'completed' ? 2 : null);
    delete tree.lanes[1].history.events[3].answer_hash;
    const [gap] = read(tree).findings;
    assert.equal(gap.tone,'warning');
    assert.equal(gap.hops[0].answer,null);
  }
});

test('only recovery in the failing task counts, and a subsequent failure supersedes a success', () => {
  const analyze = rows => read(pair(undefined,[...rows,reply('PRIVATE answer')])).findings;
  const [recovered] = analyze([...run(),...run(2,0)]);
  assert.equal(recovered.tone,'success');
  const regression = analyze([...run(),...run(2,0),...run(3)]);
  assert.deepEqual(regression.map(f => [f.index,f.tone,f.recovery.status]),[[6,'danger','no_retry'],[2,'danger','failed_again']]);
  const [partial] = analyze([...run(),run(2,0)[0]]);
  assert.equal(partial.tone,'warning');
  assert.equal(partial.recovery.status,'uncertain');
  for (const kind of ['api.error','hook.summary']) {
    const [other] = analyze([{kind,error:true,failure_ref:ref(1)}]);
    assert.equal(other.recovery.status,'not_applicable');
    assert.equal(other.tone,'warning');
  }
});

test('metadata, stale references, incomplete reads, duplicate sources and changed links fail closed', () => {
  assert.deepEqual(analyzeFailureTree({get lanes(){throw Error('metadata read');}}).findings,[]);
  const empty = {lanes:[],gaps:['Missing ancestor']};
  assert.deepEqual(read(empty),{findings:[],gaps:empty.gaps});
  const wrong = analyzeFailureTree(pair(),{...enabled,ref:ref(1)});
  assert.deepEqual(wrong.findings,[]);
  assert.match(wrong.gaps[0],/no longer matches/);
  for (const change of [
    lanes => lanes[0].history.partial = true, lanes => lanes[1].history.limited = true,
    lanes => lanes[1].parent = 1, lanes => lanes[1].history.events[2].inherited = true,
    lanes => lanes[0].history.events[1].id = 'new', lanes => lanes[1].history.session.generation++,
    lanes => lanes.push(lanes[1]), lanes => lanes[1].history.events[2].source.reader_id = 'other',
  ]) {
    const tree = pair();
    change(tree.lanes);
    const {findings,gaps} = read(tree);
    assert.deepEqual(findings,[]);
    assert.ok(gaps.length);
  }
  const duplicate = pair(undefined,[...run(),...run(2)]);
  duplicate.lanes[1].history.events[4].failure_ref = ref(1);
  const {findings,gaps} = read(duplicate);
  assert.deepEqual(findings,[]);
  assert.match(gaps[0],/unique reference/);
});

test('a noisy root cannot hide a child or an older selected failure', () => {
  const rows = Array.from({length:200},(_,i) => ({kind:'api.error',error:true,failure_ref:ref(i+1)}));
  const tree = family(history('root',null,[...rows,...launch('child')]),history('child','root',run()));
  tree.gaps.push('Other agent omitted.');
  const {findings,gaps} = analyzeFailureTree(tree,{...enabled,ref:ref(1)});
  assert.equal(findings.length,128);
  assert.equal(findings[0].index,0);
  assert.equal(findings[0].lane,0);
  assert.ok(findings.some(f => f.lane === 1));
  assert.equal(gaps[0],tree.gaps[0]);
  assert.match(gaps[1],/73 earlier failures omitted/);
});

test('a child return between failure and successful retry cannot create a false claim conflict', () => {
  const tree = family(
    history('root',null,[prompt,...launch('worker'),returned('worker'),reply('All tests passed.')]),
    history('worker','root',[prompt,...run(),...launch('leaf'),returned('leaf','worker'),...run(2,0),reply('PRIVATE answer')]),
    history('leaf','worker',[prompt,reply('PRIVATE answer')]));
  tree.selected = 1;
  for (const options of [enabled,{...enabled,ref:ref(1)}]) {
    const [item] = analyzeFailureTree(tree,options).findings;
    assert.equal(item.tone,'warning');
    assert.equal(item.hops[0].claim,4);
    assert.equal(item.recovery.status,'uncertain');
    assert.match(item.recovery.title,/child return/);
  }
});

test('a matching fragment of a split Codex answer or return cannot order a claim', () => {
  for (const lane of [0,1]) {
    const tree = pair([reply('other block'),returned('child'),reply()],[...run(),reply('other block'),reply('PRIVATE answer')]);
    const {events} = tree.lanes[lane].history;
    events[4].source.offset = events[3].source.offset;
    const [item] = read(tree).findings;
    assert.equal(item.tone,'warning');
    assert.equal(item.hops[0].answer,null);
    assert.equal(item.hops[0].completion,null);
  }
});
