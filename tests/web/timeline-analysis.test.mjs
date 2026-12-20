import test from 'node:test';
import assert from 'node:assert/strict';
import {timelineFrame} from '../../internal/dashboard/web/timeline-frame.mjs';
import {timelineAnalysis} from '../../internal/dashboard/web/timeline-analysis.mjs';

const ref = (lane,index) => ({lane,index});
const step = (lane,index,extra = [],links = []) => ({
  lane,index,links,predecessors:[...(index ? [ref(lane,index-1)] : []),...extra],
});
const note = (time = '02') => ({kind:'message.assistant',time:'2026-01-01T00:00:' + time + 'Z',time_status:'source'});
function wait(call_id, start = '01', end = '04', tool = 'collaboration.wait_agent') {
  const id = 'request-' + call_id;
  return [
    {...note(start),kind:'tool.requested',id,tool,call_id,correlation_status:'pending',
      native_type:'response_item:function_call',coordination:{operation:'wait_agent'}},
    {...note(end),kind:'tool.result',id:'result-' + call_id,tool,call_id,correlation_status:'paired',
      native_type:'response_item:function_call_output',request:{id,call_id}},
  ];
}
function lane(entries) {
  const events = entries.map((e,i) => ({...e,source:{kind:'jsonl',reader_id:'r',path:'/example',
    generation:1,offset:i*100,...e.source}}));
  return {history:{events}};
}
function analyze(entries, count = entries.length) {
  const steps = entries.map((_,i) => step(0,i));
  return timelineAnalysis(timelineFrame(steps,count),[lane(entries)],steps[count-1]);
}

test('a late receipt can reveal a previously hidden cross-agent launch edge', () => {
  const lanes = [lane([note(),note(),note()]),lane([note(),note()])];
  const steps = [step(0,0),step(0,1),step(1,0,[ref(0,0)],[{...ref(0,0),requires:ref(0,2)}]),
    step(1,1),step(0,2)];
  const run = n => timelineAnalysis(timelineFrame(steps,n),lanes,steps[3]).path;
  assert.deepEqual(run(5),[ref(0,0),ref(1,0),ref(1,1)]);
  assert.deepEqual(run(4),[ref(1,0),ref(1,1)]);
  assert.deepEqual(run(2),[]);
});

test('choose one longest chain to the selected step, preferring a visible join on a tie', () => {
  const lanes = [lane(Array(6).fill(note())),lane(Array(2).fill(note())),lane(Array(2).fill(note()))];
  const steps = [
    step(0,0),step(0,1),step(1,0,[ref(0,0)],[ref(0,0)]),
    step(0,2),step(1,1),step(2,0,[ref(0,1)],[ref(0,1)]),
    step(0,3,[ref(1,1)],[ref(1,1)]),step(2,1),
    step(0,4),step(0,5,[ref(2,1)],[ref(2,1)]),
  ];
  const frame = timelineFrame(steps,steps.length);
  assert.deepEqual(timelineAnalysis(frame,lanes,steps[6]).path,[ref(0,0),ref(1,0),ref(1,1),ref(0,3)]);
  assert.deepEqual(timelineAnalysis(frame,lanes,steps[9]).path,[
    ref(0,0),ref(1,0),ref(1,1),ref(0,3),ref(0,4),ref(0,5),
  ]);
  assert.deepEqual(timelineAnalysis(frame,lanes,steps[7]).path,[ref(0,0),ref(0,1),ref(2,0),ref(2,1)]);
});

test('a longer completed branch wins even when the parent has more recent timestamps', () => {
  const lanes = [lane([note('30'),note('31'),note('32')]),lane(Array(3).fill(note('04')))];
  const steps = [step(0,0),step(0,1),step(1,0,[ref(0,0)],[ref(0,0)]),step(1,1),step(1,2),
    step(0,2,[ref(1,2)],[ref(1,2)])];
  assert.deepEqual(timelineAnalysis(timelineFrame(steps,6),lanes,steps[5]).path,[
    ref(0,0),ref(1,0),ref(1,1),ref(1,2),ref(0,2),
  ]);
});

test('reveal and rewind a same-source wait, including late duplicate request and result IDs', () => {
  const [start,end] = wait('x');
  for (const duplicate of [start,end]) {
    const entries = [start,note(),end,{...duplicate,id:'other'}];
    assert.deepEqual(analyze(entries,3).waits,[{lane:0,index:0,result:2,ms:3000}]);
    for (const count of [4,2,1]) {
      const result = analyze(entries,count);
      assert.deepEqual(result.waits[0],{lane:0,index:0,result:null,ms:null});
      assert.match(result.gaps[0],/no unique response/);
    }
    assert.deepEqual(analyze(entries,3).gaps,[]);
  }
});

test('overlapping waits stay separate and unrelated lanes can reuse IDs and skew clocks', () => {
  const [a,b] = wait('a','20','30'), [c,d] = wait('b','21','28');
  const lanes = [lane([a,c,d,b]),lane(wait('a','01','02'))];
  const steps = [step(0,0),step(1,0),step(0,1),step(1,1),step(0,2),step(0,3)];
  const {waits,gaps} = timelineAnalysis(timelineFrame(steps,6),lanes,steps[5]);
  assert.deepEqual(waits,[
    {lane:0,index:0,result:3,ms:10000},{lane:1,index:0,result:1,ms:1000},{lane:0,index:1,result:2,ms:7000},
  ]);
  assert.deepEqual(gaps,[]);
});

test('source clock checks preserve zero, sub-millisecond rounding and interleaved reversals', () => {
  assert.equal(analyze(wait('a','01','01')).waits[0].ms,0);
  assert.equal(analyze(wait('a','01.999999999','02.001')).waits[0].ms,1);
  const [a,b] = wait('w');
  const unavailable = [
    [a,{...b,time_status:'missing',observed_at:b.time,duration_ms:3000}],
    [a,{...b,time:'2026-02-30T00:00:03Z'}],
    [a,{...b,duration_ms:2999}],
    [a,note('05'),b],
    [a,note('02.000000002'),note('02.000000001'),b],
    [a,{...note(),time_status:'invalid'},b],
    wait('w','03','02'),
  ];
  for (const entries of unavailable) {
    const result = analyze(entries);
    assert.deepEqual(result.waits,[{lane:0,index:0,result:entries.length-1,ms:null}]);
    assert.match(result.gaps[0],/source times/);
  }
  const entries = [note('20'),a,note(),b,note('01')];
  assert.equal(analyze(entries).waits[0].ms,3000);
});

test('ambiguous tool identity, source drift, or partial pairing withhold the result', () => {
  const [a,b] = wait('w');
  for (const patch of [{tool:'exec_command'},{request:{id:'other',call_id:'w'}},{partial_record:true},
    {source:{reader_id:'changed'}},{source:{offset:0}},{inherited:true},{checkpoint_replay:true},{native_type:'user'},{correlation_status:'ambiguous'}]) {
    assert.deepEqual(analyze([a,{...b,...patch}]).waits,[{lane:0,index:0,result:null,ms:null}]);
  }
});

test('require recognized native agent waits and never read the unrevealed tail', () => {
  const [a,b] = wait('w','01','03','wait');
  a.coordination.operation = 'wait';
  assert.equal(analyze([a,b]).waits[0].ms,2000);
  const entries = [{...a,tool:'functions.wait'},{...a,tool:'shell.wait'},{...a,coordination:undefined}];
  assert.deepEqual(analyze(entries).waits,[]);
  const steps = [step(0,0),step(0,1),step(1,0)];
  const lanes = [lane([a,b]),{get history(){throw Error('hidden lane');}}];
  Object.defineProperty(lanes[0].history.events,1,{get(){throw Error('hidden reply');}});
  assert.deepEqual(timelineAnalysis(timelineFrame(steps,1),lanes,steps[0]).waits,[{lane:0,index:0,result:null,ms:null}]);
});

test('reject a partially observed wait and accept strict assistant/user and native function pairs', () => {
  const [a,b] = wait('w','02','05','wait_agent');
  assert.deepEqual(analyze([{...a,partial_record:true},b]).waits,[{lane:0,index:0,result:null,ms:null}]);
  const tool = [{...a,native_type:'assistant'}, {...b,native_type:'user',duration_ms:3000}];
  assert.deepEqual(analyze(tool).waits,[{lane:0,index:0,result:1,ms:3000}]);
  assert.equal(analyze(wait('codex','02','05','functions.wait_agent')).waits[0].ms,3000);
});
