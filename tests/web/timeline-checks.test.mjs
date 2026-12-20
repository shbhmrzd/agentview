import test from 'node:test';
import assert from 'node:assert/strict';
import {timelineChecks} from '../../internal/dashboard/web/timeline-checks.mjs';

const command = 'go test ./...';
const ok = 'ok  cart  0.03s';
function pair(id, cmd = command, output = ok, exit = 0, dir = '/cart') {
  const tool = cmd ? 'exec_command' : 'apply_patch';
  const common = {call_id:id,tool,captured:true,context_cwd:dir};
  return [
    {...common,id,kind:'tool.requested',native_type:'response_item:function_call',
      correlation_status:'pending',content:JSON.stringify(cmd ? {cmd} : {patch:'change'})},
    {...common,id:id+'-result',kind:'tool.result',native_type:'response_item:function_call_output',
      correlation_status:'paired',request:{id,call_id:id},content:JSON.stringify({exit_code:exit,output}),
      outcome:{basis:'recorded_process_exit; not overall task outcome',exit_code:exit,status:exit ? 'failure' : 'success'}},
  ];
}
function lane(id, events, extra = {}) {
  const session = {session_id:id,agent:'codex',status:'watching',path:'/'+id,capture_mode:'file_observation'};
  return {history:{session,events:events.map((e,i) => ({...e,source:{
    path:session.path,offset:i*2,generation:1,reader_id:'read',kind:'jsonl'}})),...extra}};
}
const show = (lanes,...lengths) => timelineChecks({lengths},lanes,{includeContent:true});

test('reveal and rewind withdraw later edits, results and reruns', () => {
  const lanes = [lane('p',[...pair('a'),...pair('edit',null),...pair('b')])];
  const view = n => show(lanes,n);
  assert.equal(view(1).checks[0].outcome,'unknown');
  assert.equal(view(1).checks[0].index,0);
  assert.equal(view(2).checks[0].outcome,'passed');
  assert.equal(view(2).checks[0].index,1);
  assert.equal(view(3).edits.length,0);
  assert.deepEqual(view(4).edits,[{lane:0,index:3}]);
  assert.equal(view(4).checks[0].stale,true);
  assert.equal(view(5).checks[0].stale,true);
  assert.match(view(6).checks[0].context,/Rechecked by attempt 2/);
  assert.equal(view(6).checks[0].stale,false);
  assert.doesNotMatch(JSON.stringify(view(2)),/Rechecked|Before latest edit|After latest edit/);
});

test('another agent, scope or directory cannot refresh an earlier passing check', () => {
  const parent = lane('p',[...pair('a'),...pair('edit',null),...pair('narrow','go test ./pkg'),
    ...pair('other',command,ok,0,'/copy')]);
  const child = lane('c',pair('a'));
  const rows = show([parent,child],8,2).checks;
  assert.equal(rows.length,4);
  assert.equal(rows[0].stale,true);
  assert.equal(rows[3].lane,1);
  assert.equal(rows[3].attempt,1);
  assert.match(rows[2].context,/Different directory/);
});

test('failed, empty, cached, missing and late-duplicate results stay distinct', () => {
  const events = [...pair('bad',command,'FAIL',1),...pair('none',command,'?  cart  [no test files]'),
    ...pair('old',command,'ok  cart  (cached)'),...pair('again')];
  const rows = show([lane('p',events)],8).checks;
  assert.deepEqual(rows.map(row => row.label),['Failed','No tests','Cached','Passed']);
  events.push({...events[7],id:'late'});
  assert.equal(show([lane('p',events)],9).checks.at(-1).label,'Inconclusive');
});

test('checks never inspect disabled or unrevealed content and do not trust partial data', () => {
  const secret = {get history(){throw Error('hidden source');}};
  assert.deepEqual(timelineChecks({lengths:[1]},[secret]).checks,[]);
  assert.deepEqual(show([secret],0).checks,[]);
  const gap = show([lane('p',pair('x'),{partial:true})],2);
  assert.ok(gap.gaps.length);
  assert.deepEqual(gap.checks,[]);
});
