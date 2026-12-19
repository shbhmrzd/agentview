import test from 'node:test';
import {readFile} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';
import {MAX_BUNDLE_BYTES, serializeBranch, parseBundle} from '../../internal/dashboard/web/trace-bundle.mjs';

const demo = parseOTLP(demoTrace, {includeContent:true}).spans;
const exportDemo = (i = 0) => serializeBranch(demo, demo[i].key);
const entry = (n, parent, overrides = {}) => ({
  key:'private-trace/item-' + n, traceId:'private-trace', spanId:'item-' + n,
  parentKey:parent ? 'private-trace/item-' + parent : null, links:[],
  operation:'execute_tool', provider:'openai', status:'ok',
  start:'1794700800000000001', end:'1794700800100000001', ...overrides,
});

test('replay preserves relative timing and explicit evidence without native identities', () => {
  const text = exportDemo();
  for (const row of demo) {
    for (const field of ['traceId','spanId','start','end','source','name','tool','input','output']) {
      if (row[field]) assert.equal(text.includes(row[field]),false,field);
    }
  }
  assert.equal(serializeBranch([...demo].reverse(),demo[0].key),text);
  const parsed = parseBundle(text);
  assert.equal(parsed.omitted,0);
  assert.equal(parsed.duplicates,0);
  assert.match(parsed.warnings.join(' '),/aliases/);
  const {rows,timing} = analyzeTrace(parsed.spans);
  assert.deepEqual(timing,analyzeTrace(demo).timing);
  assert.equal(rows[0].start,'0');
  assert.equal(rows[3].status,'error');
  assert.equal(rows[5].parentKey,rows[2].key);
  assert.deepEqual(rows[5].links,[rows[3].key]);
  assert.ok(rows.every(s => !s.answer && !s.input && !s.output && !s.sessionRef &&
    s.inputTokens === null && s.outputTokens === null && s.traceId === 'bundle'));
});

test('the public example comes from the documented review branch in the synthetic demo', async () => {
  const sample = await readFile(new URL('../../testdata/trace-branch.synthetic.json',import.meta.url),'utf8');
  const imported = parseOTLP(demoTrace,{includeContent:true});
  const root = imported.spans.find(s => s.name === 'Review test failure');
  const text = serializeBranch(imported.spans,root.key,imported);
  assert.equal(sample.trimEnd(),JSON.stringify(JSON.parse(text),null,2));
  const replay = parseBundle(sample);
  assert.equal(replay.spans.length,5);
  assert.equal(replay.spans[1].status,'error');
  assert.deepEqual(replay.spans[3].links,['bundle/span-002']);
  assert.equal(analyzeTrace(replay.spans).timing.overlapMs,670);
});

test('nested branches preserve only descendants, with parent and boundary link gaps', () => {
  const review = parseBundle(exportDemo(2));
  assert.equal(review.spans.length,5);
  assert.equal(review.omitted,3);
  assert.throws(() => serializeBranch(review.spans,review.spans[0].key),/original trace/);
  assert.equal(review.spans[0].parentKey,null);
  assert.equal(review.spans[0].start,'0');
  assert.equal(analyzeTrace(review.spans).timing.overlapMs,670);
  assert.match(review.warnings.join(' '),/parent/);
  for (const i of [3,5]) {
    const one = parseBundle(exportDemo(i));
    assert.equal(one.spans.length,1);
    assert.deepEqual(one.spans[0].links,[]);
    assert.match(one.warnings.join(' '),/1 link omitted/);
  }
});

test('original import gaps remain distinct from later branch omissions', () => {
  const info = {omitted:17,duplicates:2,warnings:['PRIVATE-CANARY'],extra:'PRIVATE-CANARY'};
  const text = serializeBranch(demo,demo[2].key,info);
  assert.doesNotMatch(text,/PRIVATE-CANARY/);
  assert.deepEqual(JSON.parse(text).originalImport,{omitted:17,duplicates:2,hasWarnings:true});
  const replay = parseBundle(text);
  assert.equal(replay.omitted,3);
  assert.equal(replay.duplicates,0);
  assert.match(replay.warnings.join(' '),/17 records omitted · 2 duplicates collapsed · warnings present/);
  assert.match(replay.warnings.join(' '),/additional gaps/);
  assert.match(parseBundle(exportDemo()).warnings.join(' '),/counts unavailable/);
  const doc = JSON.parse(text);
  for (const patch of [{omitted:'17'},{duplicates:-1},{omitted:1e9},{hasWarnings:1},{note:'PRIVATE-CANARY'}]) {
    const originalImport = {...doc.originalImport,...patch};
    assert.throws(() => parseBundle(JSON.stringify({...doc, originalImport})),/Invalid/);
  }
  assert.throws(() => serializeBranch(demo,demo[0].key,{...info,omitted:1e9}),/Invalid/);
});

test('no titles, payloads, judgments, paths or arbitrary serialized fields survive', () => {
  const secret = 'PRIVATE-CANARY';
  const root = entry(1,null,{
    provider:secret, operation:secret, status:secret, tool:secret, source:'/tmp/'+secret,
    path:secret, model:secret, name:secret, answer:secret, sessionRef:{sessionID:secret},
    input:secret, output:secret, metadata:{annotation:secret}, title:secret, links:[secret],
    inputTokens:912345678, outputTokens:987654321, invalidParent:true,
  });
  const text = serializeBranch([root],root.key);
  assert.doesNotMatch(text,/PRIVATE|private|912345678|987654321|17947008/);
  const parsed = parseBundle(text);
  const [span] = parsed.spans;
  assert.deepEqual([span.operation,span.provider,span.status],['unknown','unknown','unset']);
  assert.match(parsed.warnings.join(' '),/parent/);
  assert.match(parsed.warnings.join(' '),/1 link omitted/);
  assert.doesNotMatch(JSON.stringify(parsed),/PRIVATE|private/);
});

test('links do not expand scope and identical span IDs in other traces do not join', () => {
  const root = entry(1,null,{links:['private-trace/item-2','other/item-2']});
  const child = entry(2,1,{links:[root.key,'unavailable']});
  // Even an invalid cross-trace parent reference must never add a descendant.
  const foreign = entry(2,1,{traceId:'other',key:'other/item-2',links:[child.key]});
  const text = serializeBranch([child,foreign,root],root.key);
  const {spans,omitted} = parseBundle(text);
  assert.equal(omitted,1);
  assert.equal(spans.length,2);
  assert.deepEqual(spans[0].links,[spans[1].key]);
  assert.deepEqual(spans[1].links,[spans[0].key]);
  assert.equal(JSON.parse(text).omittedLinks,3);
});

test('relative timing respects clock skew and cannot invent missing or invalid durations', () => {
  const root = entry(1,null);
  const spans = [
    root, entry(2,1,{start:null}), entry(3,1,{end:'1'}),
    entry(4,1,{end:'1894700800000000000'}), entry(5,1,{start:'1794700799900000001'}),
  ];
  const parsed = parseBundle(serializeBranch(spans,root.key));
  const report = analyzeTrace(parsed.spans);
  assert.equal(report.rows[0].startMs,100);
  assert.equal(report.timing.timed,2);
  assert.equal(report.timing.overlapMs,100);
  assert.match(report.warnings.join(' '),/before its parent/);
  assert.equal(report.rows.filter(s => s.durationMs === null).length,3);
  const unknown = parseBundle(serializeBranch([entry(1,null,{start:null})],root.key));
  assert.equal(analyzeTrace(unknown.spans).timing.elapsedMs,null);
});

test('invalid roots, duplicate keys and cyclic parentage do not export partial trees', () => {
  const root = entry(1,null);
  for (const spans of [[],[root,root],[entry(1,1)],[entry(1,null,{parentKey:1})],[entry(1,2),entry(2,1)],
    [entry(1,null,{links:[root.key]})], [entry(1,null,{links:['x','x']})]]) {
    assert.throws(() => serializeBranch(spans,root.key),/branch/);
  }
  assert.throws(() => serializeBranch([root],'missing-private-root'),err => !err.message.includes('private'));
});

test('the reader rejects arbitrary vocabulary, extra fields, invalid edges and malformed times', () => {
  const bundle = JSON.parse(exportDemo());
  const bad = [
    {format:'other'}, {version:2}, {version:'1'}, {omitted:500}, {omittedParent:'false'},
    {omittedLinks:-1}, {omittedLinks:1e9}, {unknown:true}, {spans:[]}, {spans:[null]},
    {spans:Array(501).fill(bundle.spans[0])},
  ];
  for (const patch of bad) {
    assert.throws(() => parseBundle(JSON.stringify({...bundle,...patch})),/Invalid/);
  }
  for (const patch of [
    {provider:'private-label'}, {operation:'private-operation'}, {status:'success'}, {model:'private-model'},
    {sessionRef:{source:'codex'}}, {parent:null}, {parent:1}, {parent:2}, {parent:'0'}, {parent:-1},
    {links:'bad'}, {links:[0,0]}, {links:[-1]}, {links:[1]}, {links:[8]}, {links:[1.5]},
    {startMs:'5'}, {startMs:0.3}, {startMs:null}, {startMs:-1}, {endMs:1}, {endMs:1e12},
  ]) {
    const rows = [...bundle.spans];
    rows[1] = {...rows[1],...patch};
    assert.throws(() => parseBundle(JSON.stringify({...bundle,spans:rows})),err =>
      /Invalid/.test(err.message) && !err.message.includes('private'));
  }
  assert.throws(() => parseBundle('private-json'),err => !err.message.includes('private'));
  assert.throws(() => parseBundle(demoTrace),/Invalid/);
});

test('maximum deep chain and link counts remain bounded, larger input is rejected', () => {
  const spans = Array.from({length:500},(_,i) => entry(i+1,i,{
    links:Array.from({length:64},(_,j) => 'private-trace/item-' + ((i+j+1)%500+1)),
  }));
  const text = serializeBranch(spans,spans[0].key);
  assert.ok(Buffer.byteLength(text) <= MAX_BUNDLE_BYTES);
  assert.equal(analyzeTrace(parseBundle(text).spans).rows.at(-1).depth,499);
  assert.throws(() => serializeBranch([...spans,entry(501,500)],spans[0].key));
  spans[0].links.push('another');
  assert.throws(() => serializeBranch(spans,spans[0].key));
  assert.throws(() => parseBundle('é'.repeat(MAX_BUNDLE_BYTES/2+1)),/256 KiB/);
});

test('a self link outside the selected branch cannot block an unrelated export', () => {
  const root = entry(1,null);
  const other = entry(2,null,{traceId:'second',key:'second/item-2',links:['second/item-2']});
  const bundle = parseBundle(serializeBranch([root,other],root.key));
  assert.equal(bundle.spans.length,1);
  assert.equal(bundle.omitted,1);
  assert.throws(() => serializeBranch([root,other],other.key),/branch/);
});
