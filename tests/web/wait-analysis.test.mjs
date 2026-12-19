import test from 'node:test';
import assert from 'node:assert/strict';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';
import {analyzeWaits} from '../../internal/dashboard/web/wait-analysis.mjs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {parseBundle,serializeBranch} from '../../internal/dashboard/web/trace-bundle.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';

function call(id, start, end, extra = {}) {
  const ns = ms => ms === null ? null : String(1794700800000000001n + BigInt(ms)*1000000n);
  return Object.freeze({
    key:'t/' + id, traceId:'t', spanId:id, parentKey:null, links:[], start:ns(start), end:ns(end),
    operation:'execute_tool', tool:'exec', ...extra,
  });
}
const analyze = spans => analyzeWaits(analyzeTrace(spans));
const agent = {operation:'invoke_agent'};
const model = {operation:'chat'};
const wait = {tool:'wait_agent'};

test('the whole demo partitions time including concurrent tools and model calls', () => {
  const {spans} = parseOTLP(demoTrace);
  const measured = analyze(spans);
  assert.equal(measured.elapsedMs,4800);
  assert.deepEqual(measured.exclusiveMs,{tool:870,model:2330,wait:null,overlap:670,uncovered:930});
  assert.equal(measured.peak.count,2);
  assert.equal(measured.peak.offsetMs,1210);
  assert.deepEqual(measured.peak.examples.map(e => e.ordinal),[4,5]);
  assert.equal(measured.unnamedTools,3);
  assert.equal(measured.calls.tool.longest.ordinal,5);
  assert.equal(measured.calls.model.longest.ordinal,8);
  assert.equal(measured.waitUnionMs,null);
  assert.equal(measured.criticalPathMs,null);
  const replay = parseBundle(serializeBranch(spans,spans[0].key));
  const branch = analyze(replay.spans);
  assert.equal(branch.branch,true);
  assert.deepEqual(branch.exclusiveMs,measured.exclusiveMs);
});

test('serial calls, gaps and touching endpoints have no measured overlap', () => {
  const spans = [call('p',0,100,agent),call('first',5,22),call('second',22,42,model),
    call('third',67,90,model),call('point',56,56)];
  const result = analyze(spans);
  assert.deepEqual(result,analyze([...spans].reverse()));
  assert.deepEqual(result.exclusiveMs,{tool:17,model:43,wait:null,overlap:0,uncovered:40});
  assert.deepEqual(result.longestGap,{startMs:42,endMs:67,durationMs:25});
  assert.equal(result.peak,null);
});

test('parallel ten-second calls and nested attempts cannot double the window', () => {
  const spans = [call('a',0,10000),call('b',0,10000,model),
    call('nested',200,300,{parentKey:'t/a'}),call('retry',250,500,{links:['t/nested']})];
  const result = analyze(spans);
  assert.equal(result.elapsedMs,10000);
  assert.deepEqual(result.exclusiveMs,{tool:0,model:0,wait:null,overlap:10000,uncovered:0});
  assert.equal(result.peak.count,4);
  assert.equal(result.peak.examples.length,2);
  assert.equal(result.longestGap,null);
  assert.equal(result.criticalPathMs,null);
});

test('names identify wait calls, never successful joins or inferred blocking time', () => {
  const result = analyze([call('timeout',0,10,{...wait,status:'error',output:'PRIVATE timeout'}),
    call('wait',5,12,{tool:'collaboration.wait_agent'}),call('work',9,14,model),
    call('maybe',14,22,{name:'wait_agent',tool:'wait_agent_later'}),
    call('ambiguous',22,24,{tool:'wait'}),call('not-tool',24,25,{...model,...wait})]);
  assert.equal(result.waitUnionMs,12);
  assert.equal(result.calls.wait.total,2);
  assert.equal(result.calls.wait.longest.key,'t/timeout');
  assert.deepEqual(result.exclusiveMs,{tool:10,model:3,wait:5,overlap:7,uncovered:0});
  assert.equal(result.criticalPathMs,null);
  assert.doesNotMatch(JSON.stringify(result),/PRIVATE/);
});

test('missing ends, invalid times and unmeasured operations never establish wait duration', () => {
  const spans = [call('missing',5,null,wait),call('bad',4,3,wait),call('no-start',null,1000)];
  const unknown = analyze(spans);
  assert.equal(unknown.elapsedMs,null);
  assert.deepEqual(unknown.exclusiveMs,{tool:null,model:null,wait:null,overlap:null,uncovered:null});
  assert.equal(unknown.waitUnionMs,null);
  assert.equal(unknown.calls.wait.total,2);
  assert.equal(unknown.calls.wait.timed,0);
  assert.equal(analyze([]).elapsedMs,null);
  const partial = analyze([...spans,call('wrapper',0,3,agent)]);
  assert.equal(partial.timed,1);
  assert.equal(partial.elapsedMs,5);
  assert.equal(partial.exclusiveMs.uncovered,5);
  assert.equal(partial.exclusiveMs.wait,null);
  assert.equal(partial.waitUnionMs,null);
  assert.equal(analyze([call('instant',2,2,wait)]).waitUnionMs,0);
});

test('out-of-parent intervals, cycles and directional links never become dependencies', () => {
  const skew = analyze([call('child',0,12,{parentKey:'t/p'}), call('p',1,10,agent)]);
  assert.equal(skew.outsideParent,1);
  assert.equal(skew.criticalPathMs,null);
  const cycle = analyze([call('a',0,1,{parentKey:'t/b'}),call('b',1,4,{parentKey:'t/a'})]);
  assert.equal(cycle.cycle,true);
  assert.equal(cycle.criticalPathMs,null);
  assert.equal(analyze([call('x',0,1),call('y',4,6,{links:['t/x']})]).criticalPathMs,null);
});

test('decimal source clocks retain sub-millisecond precision before subtraction', () => {
  const result = analyze([call('tiny',0,0,{end:'1794700800000000004'}),
    call('second',0,0,{...model,start:'1794700800000000002',end:'1794700800000000006'})]);
  assert.equal(result.elapsedMs,0.000005);
  assert.equal(result.exclusiveMs.overlap,0.000002);
  assert.equal(result.exclusiveMs.model,0.000002);
  assert.equal(result.exclusiveMs.tool,0.000001);
});

test('evidence examples stay bounded and ambiguous trace identity is rejected', () => {
  const spans = Array.from({length:500},(_,i) => call(String(i),0,10));
  const result = analyze(spans);
  assert.equal(result.peak.count,500);
  assert.equal(result.peak.examples.length,2);
  assert.equal(result.elapsedMs,10);
  assert.throws(() => analyzeWaits({rows:[...spans,call('extra',0,1)]}),/500/);
  assert.throws(() => analyzeWaits({rows:[spans[0],spans[0]]}),/unique/);
  assert.throws(() => analyzeWaits({rows:[spans[0],call('x',0,1,{traceId:'b',key:'b/x'})]}),/one trace/);
});
