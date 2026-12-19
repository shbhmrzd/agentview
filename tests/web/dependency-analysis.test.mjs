import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';
import {analyzeWaits} from '../../internal/dashboard/web/wait-analysis.mjs';
import {parseBundle,serializeBranch} from '../../internal/dashboard/web/trace-bundle.mjs';

const fixture = readFileSync(new URL('../../testdata/dependency-path.synthetic.json',import.meta.url),'utf8');
const attr = (key,stringValue) => ({key,value:{stringValue}});
const origin = value => attr('agentview.work.origin',value);
const ns = ms => String(1800000000000000001n + BigInt(ms)*1000000n);
function read(edit = () => {}) {
  const doc = JSON.parse(fixture);
  edit(doc.resourceSpans[0].scopeSpans[0].spans);
  const records = parseOTLP(JSON.stringify(doc));
  const graph = analyzeTrace(records.spans);
  return {records,graph,wait:analyzeWaits(graph,records)};
}
const path = edit => read(edit).wait.dependency;
const unavailable = (edit,why) => {
  const result = path(edit);
  assert.match(result.reason,why);
  assert.equal(result.durationMs,undefined);
  assert.equal(result.steps,undefined);
};

test('parallel calls, a two-way join and an uncovered gap have distinct meanings', () => {
  const {records,graph,wait} = read();
  assert.deepEqual(graph.timing,{elapsedMs:12500,overlapMs:10000,timed:5,total:5,toolTimed:2,toolTotal:2});
  assert.equal(wait.excluded,2);
  assert.equal(wait.calls.tool.total,2);
  assert.equal(wait.total,graph.timing.total);
  assert.equal(wait.elapsedMs,graph.timing.elapsedMs);
  assert.deepEqual(wait.exclusiveMs,{tool:0,model:2000,wait:null,overlap:10000,uncovered:500});
  assert.equal(wait.dependency.durationMs,12000);
  assert.equal(wait.dependency.connected,4);
  assert.equal(wait.dependency.tied,true);
  assert.deepEqual(wait.dependency.steps.map(s => s.ordinal),[2,3,5]);
  assert.equal(wait.criticalPathMs,null);
  assert.deepEqual(path(rows => rows.reverse()),wait.dependency);
  assert.deepEqual(path(rows => rows[4].links.reverse()),wait.dependency);
  assert.doesNotMatch(JSON.stringify(records),/synthetic-clock|Copied work|Plan/);
  assert.equal(graph.rows.at(-1).durationMs,48900);
  assert.equal(graph.rows.at(-1).startMs,null);
  assert.equal(graph.rows.at(-1).excluded,'inherited');
});

test('exact clocks resolve a join with one nanosecond difference and allow touching intervals', () => {
  const result = path(rows => { rows[2].endTimeUnixNano = String(BigInt(ns(11000))-1n); });
  assert.equal(result.durationMs,12000);
  assert.equal(result.tied,false);
  assert.deepEqual(result.steps.map(s => s.ordinal),[2,4,5]);
  unavailable(rows => { rows[2].startTimeUnixNano = String(BigInt(ns(1000))-1n); },/finishes after/);
  const shorter = path(rows => { rows[2].endTimeUnixNano = ns(5000); rows[3].endTimeUnixNano = ns(5100); });
  assert.equal(shorter.durationMs,6100);
});

test('replayed, inherited and uncertain origins propagate, even before the earliest current start', () => {
  for (const value of ['replayed','inherited','invalid']) {
    const {graph,wait} = read(rows => {
      rows[5].attributes[2] = origin(value);
      rows[5].startTimeUnixNano = ns(-20000);
      rows[6].attributes.push(origin('current'));
      rows[6].startTimeUnixNano = ns(-10100);
    });
    assert.equal(graph.timing.elapsedMs,12500);
    assert.equal(graph.timing.overlapMs,10000);
    assert.equal(graph.rows[0].startMs,0);
    assert.equal(graph.rows[2].startMs,null);
    assert.equal(wait.peak.count,2);
    assert.equal(wait.excluded,2);
    assert.equal(wait.calls.tool.longest.durationMs,10000);
    assert.equal(wait.dependency.durationMs,12000);
  }
  const {graph,wait} = read(rows => rows[0].attributes.push(origin('inherited')));
  assert.equal(graph.timing.elapsedMs,null);
  assert.equal(wait.elapsedMs,null);
  assert.equal(wait.peak,null);
  assert.equal(wait.calls.tool.total,0);
  assert.equal(wait.excluded,7);
  assert.match(wait.dependency.reason,/excluded/);
});

test('ordinary and missing links, excluded endpoints and omitted records cannot establish a path', () => {
  unavailable(rows => rows.forEach(row => row.links?.forEach(link => { delete link.attributes; })),/No explicit/);
  unavailable(rows => { rows[4].links[0].spanId = 'bbbbbbbbbbbbbbbb'; },/missing/);
  unavailable(rows => { rows[4].links[0].traceId = 'b'.repeat(32); },/outside/);
  unavailable(rows => { rows[4].links[0].spanId = rows[6].spanId; },/excluded/);
  unavailable(rows => { rows[3].parentSpanId = 'ffffeeee00000000'; },/excluded/);
  unavailable(rows => { rows[2].droppedAttributesCount = 1; },/excluded/);
  unavailable(rows => { delete rows[3].endTimeUnixNano; },/missing/);
  unavailable(rows => { rows[3].endTimeUnixNano = ns(500); },/reversed/);
  unavailable(rows => { rows[0].endTimeUnixNano = ns(12000); },/outside its parent/);
  unavailable(rows => rows.push({}),/omitted/);
  assert.equal(path(rows => rows.push(rows[3])).durationMs,12000);
});

test('malformed, duplicate and clipped annotations cannot silently shorten a path', () => {
  for (const edit of [
    row => { row.droppedLinksCount = 1; },
    row => { row.links[0].droppedAttributesCount = 1; },
    row => { row.links[0].attributes[0].value.intValue = 1; },
    row => { row.links[0].attributes[0].value.stringValue = 'PRIVATE'; },
    row => { row.links[0].attributes.push(row.links[0].attributes[0]); },
    row => { row.links.push(row.links[0]); },
    row => { row.links[0].spanId = 'bad'; },
    row => { for (let i = 0; i < 65; i++) row.links.push({traceId:row.traceId,spanId:String(100+i).padStart(16,'0')}); },
  ]) {
    const {records,wait} = read(rows => edit(rows[4]));
    assert.match(wait.dependency.reason,/malformed/);
    assert.doesNotMatch(JSON.stringify(records),/PRIVATE/);
  }
});

test('clock domains are exact, never inferred and never exported as raw labels', () => {
  unavailable(rows => { rows[1].attributes.pop(); },/shared clock/);
  unavailable(rows => { rows[1].attributes.push(rows[1].attributes[1]); },/invalid/);
  for (const clock of ['Synthetic-clock','clock ','unknown','p'.repeat(65)]) {
    const {records,graph,wait} = read(rows => { rows[1].attributes[1].value.stringValue = clock; });
    assert.equal(graph.timing.elapsedMs,null);
    assert.equal(graph.timing.overlapMs,null);
    assert.equal(graph.rows[1].durationMs,1000);
    assert.ok(graph.rows.every(row => row.startMs === null));
    assert.equal(wait.elapsedMs,null);
    assert.match(wait.dependency.reason,/Clock/);
    const replay = parseBundle(serializeBranch(records.spans,records.spans[0].key,records));
    assert.ok(replay.spans.every(span => span.start === null && span.end === null));
  }
});

test('zero-time cycles, including self references, terminate with a concrete gap', () => {
  for (const i of [1,2]) unavailable(rows => {
    rows[1].links = [{...rows[2].links[0],spanId:rows[i].spanId}];
    for (const row of rows) row.startTimeUnixNano = row.endTimeUnixNano = ns(0);
  },/cycle/);
  const zero = path(rows => { for (const row of rows) row.startTimeUnixNano = row.endTimeUnixNano = ns(0); });
  assert.equal(zero.durationMs,0);
  assert.equal(zero.tied,true);
});

test('a 500-vertex reverse-order DAG does not enumerate alternate paths', () => {
  const result = path(rows => {
    const template = rows[2], link = template.links[0];
    rows.length = 0;
    const id = n => String(n+1).padStart(16,'0');
    for (let i = 499; i >= 0; i--) {
      rows.push({...template,parentSpanId:undefined,spanId:id(i),startTimeUnixNano:ns(i),endTimeUnixNano:ns(i+1),
        links:Array.from({length:Math.min(8,i)},(_,j) => ({...link,spanId:id(i-j-1)}))});
    }
  });
  assert.equal(result.connected,500);
  assert.equal(result.durationMs,500);
  assert.equal(result.steps.length,500);
  assert.equal(result.tied,false);
});

test('branch replay strips declarations and excluded timing without shifting the current window', () => {
  const {records} = read(rows => { rows[5].startTimeUnixNano = ns(-20000); });
  const text = serializeBranch(records.spans,records.spans[0].key,records);
  assert.doesNotMatch(text,/synthetic-clock|finish_to_start|inherited|clockDomain|predecessors/);
  const replay = parseBundle(text);
  assert.match(replay.warnings.join(' '),/excluded or incompatible/);
  assert.equal(replay.spans.filter(s => s.start === null && s.end === null).length,2);
  const wait = analyzeWaits(analyzeTrace(replay.spans),replay);
  assert.equal(wait.elapsedMs,12500);
  assert.equal(wait.exclusiveMs.overlap,10000);
  assert.match(wait.dependency.reason,/Redaction/);
  const selected = serializeBranch(records.spans,records.spans[6].key,records);
  assert.equal(analyzeTrace(parseBundle(selected).spans).timing.elapsedMs,null);
});
