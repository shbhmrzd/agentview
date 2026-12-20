import test from 'node:test';
import assert from 'node:assert/strict';
import {delegationLinks} from '../../internal/dashboard/web/delegated-verification.mjs';
import {timelineOrder} from '../../internal/dashboard/web/timeline-order.mjs';
import {maxTimelineEvents, maxTimelineLanes} from '../../internal/dashboard/web/timeline-sources.mjs';

const opt = {includeContent:true};
const reportHash = 'a'.repeat(64);
const reply = (id,content = 'Checked ' + id) => ({
  id, content, kind:'message.assistant', native_type:'response_item:message', captured:true,
});
const claudeReport = {...reply('report','Report'),native_type:'assistant',answer_hash:reportHash};
const ended = {id:'end', kind:'turn.ended'};
function launch(child, state) {
  const id = 'launch-' + child;
  const common = {tool:state ? 'Task' : 'spawn_agent',call_id:id,captured:true};
  return [
    {...common,id,kind:'tool.requested',correlation_status:'pending',coordination:{operation:common.tool},
      native_type:state ? 'assistant' : 'response_item:function_call', content:'{"prompt":"Review"}'},
    {...common,id:'receipt-' + child,kind:'tool.result',correlation_status:'paired',request:{id,call_id:id},
      native_type:state ? 'user' : 'response_item:function_call_output',related_agent_ids:[child],return_state:state,
      return_hash:state === 'completed' ? reportHash : undefined,
      content:state ? 'Report' : JSON.stringify({agent_id:child})},
  ];
}
function returned(author,recipient = 'root',content = reply(author).content) {
  return {id:'return-'+author,kind:'agent.message',native_type:'response_item:agent_message',captured:true,
    communication:{author,recipient},
    content:'Message Type: FINAL_ANSWER\nTask name: ' + recipient + '\nSender: ' + author + '\nPayload:\n' + content};
}
function history(id,parent,events,agent = 'codex') {
  const claude = agent === 'claude';
  const session = {
    id, agent, path:(claude && parent ? '/root/subagents/agent-' : '/') + id + '.jsonl',
    session_id:claude ? 'root' : id, capture_mode:'file_observation', reader_id:'live',generation:1,status:'watching',
    context:parent ? {parent_thread_id:parent,agent_id:claude ? id : undefined} : {},
    parent_evidence:parent ? (claude ? 'Claude transcript directory layout' : 'native parent_thread_id') : undefined,
  };
  return {session,events:events.map((event,i) => ({...event, time:parent ? '2000-01-01' : '2099-01-01',
    source:{path:session.path,kind:'jsonl',reader_id:'read-' + id,generation:2,offset:i*10}}))};
}
function family(...histories) {
  const sessions = histories.map(h => h.session);
  return {lanes:histories.map((history,lane) => {
    if (!lane) return {history,parent:null,link:null};
    const parent = sessions.findIndex(s => s.id === history.session.context.parent_thread_id);
    const link = delegationLinks(histories[parent],sessions,opt).links.find(l => l.child.id === history.session.id);
    assert.ok(link);
    return {history,parent,link};
  }),gaps:[]};
}
function pair(ending = [returned('child')], child = [reply('child'),ended]) {
  return family(history('root',null,[...launch('child'),...ending,reply('root')]),history('child','root',child));
}
function order(snapshot) {
  const graph = timelineOrder(snapshot,opt);
  assert.equal(graph.steps.length,snapshot.lanes.reduce((sum,l) => sum+l.history.events.length,0));
  const seen = new Map();
  let level = 0;
  for (const step of graph.steps) {
    assert.ok(step.level >= level);
    level = step.level;
    const depths = step.predecessors.map(p => seen.get(p.lane+'/'+p.index));
    assert.equal(level,Math.max(-1,...depths)+1);
    seen.set(step.lane+'/'+step.index,level);
  }
  assert.equal(seen.size,graph.steps.length);
  return graph;
}
const at = (steps,lane,index) => steps.find(s => s.lane === lane && s.index === index);

test('a launch starts a branch, a receipt identifies it and only the exact answer joins back', () => {
  const snapshot = pair(), saved = structuredClone(snapshot);
  const {steps,gaps} = order(snapshot);
  assert.deepEqual(gaps,[]);
  assert.deepEqual(steps.map(s => [s.lane,s.index,s.level]),[
    [0,0,0],[0,1,1],[1,0,1],[0,2,2],[1,1,2],[0,3,3],
  ]);
  const first = at(steps,1,0);
  assert.deepEqual(first.predecessors,[{lane:0,index:0}]);
  assert.deepEqual(first.links,[
    {lane:0,index:0,label:'Launch request',requires:{lane:0,index:1}},
    {lane:0,index:1,label:'Launch receipt'},{lane:0,index:2,label:'Completed return'},
  ]);
  assert.deepEqual(steps[0].links,[{lane:1,index:0,label:'Child start',requires:{lane:0,index:1}}]);
  assert.deepEqual(at(steps,0,2).links,[{lane:1,index:0,label:'Child answer'}]);
  assert.deepEqual(at(steps,0,2).predecessors,[{lane:0,index:1},{lane:1,index:0}]);
  assert.deepEqual(at(steps,1,1).links,[]);
  assert.doesNotMatch(JSON.stringify(steps),/Checked|Review|\.jsonl|2000|2099/);
  assert.deepEqual(snapshot,saved);
});

test('multiple branches, nested launches and late joins stay stable under lane and clock permutations', () => {
  const root = history('root',null,[...launch('a'),...launch('b'),returned('b'),reply('wait'),returned('a')]);
  const a = history('a','root',[...launch('c'),returned('c','a'),reply('a')]);
  const b = history('b','root',[reply('b')]), c = history('c','a',[reply('c')]);
  function canonical(data) {
    const {steps,gaps} = order(data);
    assert.deepEqual(gaps,[]);
    const ref = s => [data.lanes[s.lane].history.session.id,s.index];
    return steps.map(s => [ref(s),s.level,s.predecessors.map(ref),s.links.map(l => [ref(l),l.label])]);
  }
  const original = canonical(family(root,a,b,c));
  const other = family(root,c,b,a);
  for (const lane of other.lanes) for (const event of lane.history.events) delete event.time;
  assert.deepEqual(canonical(other),original);
  const joined = original.find(([node]) => node[0] === 'root' && node[1] === 6);
  assert.deepEqual(joined[2],[['root',5],['a',3]]);
  assert.deepEqual(original.find(([node]) => node[0] === 'a' && node[1] === 2)[2],[['a',1],['c',0]]);
});

test('missing, ambiguous, clipped or mismatched returns leave the branch open', () => {
  for (const snapshot of [pair([]),pair([reply('message')]),pair([returned('other')]),
    pair([returned('child','root','Something else')]),pair([{...returned('child'),clipped:true}]),
    pair([returned('child'),{...returned('child'),id:'again'}]),
    pair([returned('child')],[reply('child'),reply('later')])]) {
    snapshot.gaps.push('Another source omitted.');
    const {steps,gaps} = order(snapshot);
    assert.equal(gaps[0],snapshot.gaps[0]);
    assert.match(gaps[1],/no verified return/);
    assert.ok(steps.filter(s => !s.lane).every(s => s.predecessors.every(p => !p.lane)));
    assert.ok(!steps.some(s => s.links.some(l => l.label === 'Completed return')));
  }
});

test('Claude shares a session ID and only a completed foreground task has a return edge', () => {
  for (const state of ['completed','async_launched']) {
    const root = history('root',null,[...launch('child',state),reply('root')],'claude');
    const child = history('child','root',[reply('first'),claudeReport],'claude');
    const {steps,gaps} = order(family(root,child));
    const response = at(steps,0,1);
    if (state === 'completed') {
      assert.deepEqual(gaps,[]);
      assert.deepEqual(response.links,[{lane:1,index:1,label:'Child answer'}]);
      assert.equal(response.level,3);
    } else {
      assert.match(gaps[0],/no verified return/);
      assert.equal(response.level,1);
      assert.deepEqual(response.links,[{lane:1,index:0,label:'Child start'}]);
    }
  }
});

test('opt out before reading, preserve empty-collector errors, and bound complete histories', () => {
  const hidden = {get lanes(){throw Error('metadata read');}};
  assert.deepEqual(timelineOrder(hidden).steps,[]);
  const empty = {lanes:[],gaps:['Source unavailable']};
  assert.deepEqual(timelineOrder(empty,opt),{steps:[],gaps:empty.gaps});
  assert.deepEqual(timelineOrder({lanes:Array(maxTimelineLanes+1).fill(null)},opt).steps,[]);
  const events = Array.from({length:maxTimelineEvents},(_,i) => reply('event-'+i));
  assert.equal(order(family(history('root',null,events))).steps.length,maxTimelineEvents);
  assert.deepEqual(timelineOrder(family(history('root',null,[...events,ended])),opt).steps,[]);
});

test('reject duplicate exports, stale launch, missing parents, cyclic ancestry and incomplete reads', () => {
  for (const mutate of [
    lanes => lanes.push(lanes[1]), lanes => lanes[1].parent = 3, lanes => lanes[1].parent = 1,
    lanes => lanes[0].history.session.context.parent_thread_id = 'child',
    lanes => lanes[1].history.session.id = 'root', lanes => lanes[1].history.session.path = '/root.jsonl',
    lanes => lanes[0].history.events[1].request.id = 'wrong', lanes => lanes[1].link.result = 20,
    lanes => lanes[0].history.events[0].id = 'new', lanes => lanes[1].history.session.generation++,
    lanes => lanes[1].history.events[1].source.reader_id = 'new',
    lanes => lanes[1].history.events[0].inherited = true, lanes => lanes[0].history.limited = true,
    lanes => lanes[1].history.partial = true, lanes => lanes[1].history.events[1].id = 'child',
  ]) {
    const snapshot = pair();
    mutate(snapshot.lanes);
    const {steps,gaps} = timelineOrder(snapshot,opt);
    assert.ok(gaps.length);
    assert.deepEqual(steps,[]);
  }
});

test('a reused launch ID invalidates an otherwise consistent link', () => {
  const snapshot = pair();
  const {events} = snapshot.lanes[0].history;
  events[2] = {...events[0],id:'reused',source:events[2].source};
  assert.deepEqual(timelineOrder(snapshot,opt).steps,[]);
});

test('a launch request, not a late receipt, bounds the first eligible child step', () => {
  const [request,receipt] = launch('reviewer');
  const root = history('root',null,[request,reply('one'),reply('two'),receipt]);
  const child = history('reviewer','root',[reply('reviewer')]);
  const {steps} = order(family(root,child));
  const start = at(steps,1,0);
  assert.equal(start.level,1);
  assert.equal(at(steps,0,3).level,3);
  assert.deepEqual(start.links[0].requires,{lane:0,index:3});
});

test('Claude completion cannot join an earlier report to later child work or an unproven answer', () => {
  const ask = {kind:'message.user',id:'ask',content:'Follow up'};
  const different = {...claudeReport,id:'later',content:'Different answer',answer_hash:'b'.repeat(64)};
  for (const events of [[claudeReport,ask,different],[claudeReport,ask,{...claudeReport,id:'again'}],
    [different],[claudeReport,ask],[{...claudeReport,captured:false}],[{...claudeReport,clipped:true}],
    [{...claudeReport,error:true}],[{...claudeReport,answer_hash:undefined}]]) {
    const root = history('root',null,launch('child','completed'),'claude');
    const child = history('child','root',events,'claude');
    const {steps,gaps} = order(family(root,child));
    assert.match(gaps[0],/without a unique matching final child answer/);
    assert.deepEqual(at(steps,0,1).predecessors,[{lane:0,index:0}]);
    assert.deepEqual(at(steps,0,1).links,[]);
    assert.ok(!steps.some(s => s.links.some(l => l.label === 'Completed return')));
  }
});

test('a Claude completion requires a validated return hash and an unsplit child answer', () => {
  const root = history('root',null,launch('child','completed'),'claude');
  const child = history('child','root',[reply('first'),claudeReport,ended],'claude');
  const snapshot = family(root,child);
  assert.deepEqual(at(order(snapshot).steps,0,1).links,[{lane:1,index:1,label:'Child answer'}]);
  for (const hash of [undefined,'','short','c'.repeat(64)]) {
    root.events[1].return_hash = hash;
    assert.deepEqual(at(order(snapshot).steps,0,1).links,[]);
  }
  root.events[1].return_hash = reportHash;
  child.events[1].source.offset = child.events[0].source.offset;
  assert.deepEqual(at(order(snapshot).steps,0,1).links,[]);
});

test('a second launch naming the same child invalidates frozen links', () => {
  const snapshot = pair([reply('one'),reply('two')]);
  const {events} = snapshot.lanes[0].history;
  const [request,receipt] = launch('again');
  events[2] = {...request,source:events[2].source};
  events[3] = {...receipt,source:events[3].source,related_agent_ids:['child'],content:'{"agent_id":"child"}'};
  assert.deepEqual(timelineOrder(snapshot,opt).steps,[]);
});
