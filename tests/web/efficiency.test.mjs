import test from 'node:test';
import assert from 'node:assert/strict';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {createNotebook} from '../../internal/dashboard/web/assessments.mjs';
import {compareEfficiency} from '../../internal/dashboard/web/efficiency.mjs';

const key = n => n.toString(16).padStart(16,'0');
const trace = n => n.toString(16).padStart(32,'0');
const text = (key, stringValue) => ({key, value:{stringValue}});
const counter = (name, intValue) => ({key:'gen_ai.usage.' + name + '_tokens', value:{intValue}});
const input = n => counter('input', n);
const cached = n => counter('cache_read.input', n);
const output = n => counter('output', n);
const basis = s => text('agentview.usage.basis', s);
const origin = s => text('agentview.work.origin', s);
const rule = {task:'discount', criterion:'states 20%', rubric:'v1', judge:'contains', expected:'20%'};
const timing = ms => String(1700000000000000000n + BigInt(ms) * 1000000n);
function span(id, op, options = {}) {
  const {parent, from = 0, to = 10000, status = 1, traceNo = 1, provider = 'openai',
    model = 'model-one', attrs = [], answer = '20%'} = options;
  const messages = (role, content) => JSON.stringify([{role, parts:[{type:'text', content}],
    ...(role === 'assistant' ? {finish_reason:'stop'} : {})}]);
  const data = [text('gen_ai.operation.name',op), text('gen_ai.provider.name',provider), ...attrs];
  if (op === 'chat') data.push(text('gen_ai.input.messages', messages('user','Discount?')),
    text('gen_ai.output.messages', messages('assistant',answer)), text('gen_ai.response.model', model));
  return {traceId:trace(traceNo), spanId:key(id), parentSpanId:parent && key(parent), status:{code:status},
    startTimeUnixNano:timing(from), endTimeUnixNano:timing(to), attributes:data};
}
const answer = (options = {}) => span(1,'chat',options);
const tool = (id, options) => span(id,'execute_tool',options);
const candidate = () => answer({traceNo:2, answer:'10%', to:100});
function prepare(spans) {
  const records = parseOTLP(JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]}),{includeContent:true});
  const book = createNotebook(records.spans);
  const [a,b] = [1,2].map(i => records.spans.find(row => row.spanId === key(1) && row.traceId === trace(i)));
  book.save(a.key,{...rule,version:'A'});
  book.save(b.key,{...rule,version:'B'});
  return {records,book,a,b,report:() => compareEfficiency(records,book)};
}
const inspect = (...spans) => prepare([...spans,candidate()]).report().eligible[0].runs[0];

test('faster incorrect answers stay contradicted, concurrent tools never inflate elapsed time', () => {
  const fast = candidate();
  const {records,report} = prepare([span(9,'invoke_workflow'),answer({parent:9}),tool(3,{parent:9}),
    tool(4,{parent:9,status:2}),fast,fast,tool(2,{traceNo:2,parent:1,to:90})]);
  const {outcome,runs:[a,b]} = report().eligible[0];
  assert.equal(records.duplicates,1);
  assert.equal(outcome,'Regression');
  assert.equal(a.elapsed,10000000000n);
  assert.equal(a.toolSum,20000000000n);
  assert.equal(b.elapsed,100000000n);
  assert.deepEqual([a.verdict,b.verdict],['supported','contradicted']);
  assert.deepEqual([a.errors,a.known,a.calls,b.errors,b.calls],[1,3,3,0,2]);
  assert.equal(b.evidence.length,2);
  assert.equal(a.evidence.length,4);
});

test('only leaf model operations count, cached reads are a subset and inherited descendants stay outside', () => {
  const a = inspect(
    span(8,'invoke_workflow',{attrs:[input(999)]}),
    span(7,'chat',{parent:8,attrs:[input(999)]}),
    answer({parent:7,attrs:[input(45),cached(12),output(3),basis('incremental')]}),
    span(4,'chat',{parent:8,attrs:[input(5),cached(0),output(0)]}),
    span(5,'invoke_agent',{attrs:[origin('inherited')], to:999999}),
    span(6,'chat',{parent:5,attrs:[input(100)]}),
    span(9,'chat',{attrs:[origin('replayed'),input(200)]}));
  assert.equal(a.skipped,3);
  assert.equal(a.elapsed,10000000000n);
  assert.equal(a.evidence.find(row => row.spanId === key(7)).wrapper,true);
  assert.equal(a.units[0].calls,2);
  assert.deepEqual(a.units[0].tokens,{
    inputTokens:{available:2,total:'50'}, cachedInputTokens:{available:2,total:'12'}, outputTokens:{available:2,total:'3'},
  });
  assert.equal(a.evidence.find(row => row.spanId === key(6)).excluded,'inherited');
});

test('snapshots before and after a cumulative reset stay separate and missing counters never become zero', () => {
  const a = inspect(answer({attrs:[input(500),basis('cumulative')]}),
    span(2,'chat',{attrs:[input(7),basis('cumulative')]}),
    span(3,'chat',{attrs:[input(4),output(0)]}));
  assert.equal(a.units.length,1);
  assert.deepEqual(a.units[0].tokens.inputTokens, {available:1,total:null});
  assert.deepEqual(a.units[0].tokens.outputTokens, {available:1,total:null});
  assert.deepEqual(a.units[0].tokens.cachedInputTokens, {available:0,total:null});
  assert.deepEqual(a.evidence.filter(r => r.basis === 'cumulative').map(r => r.counts),['500 / ? / ?','7 / ? / ?']);
});

test('provider and model identities scope units, malformed and repeated declarations fail closed', () => {
  const a = inspect(answer({attrs:[input(0),cached(20),output(0)]}),
    span(2,'chat',{provider:'anthropic',attrs:[input(30),basis('private')]}),
    span(3,'chat',{model:'other',attrs:[input(30),basis('incremental'),basis('incremental')]}),
    span(4,'chat',{provider:'unknown',attrs:[input(15)]}));
  assert.equal(a.units.length,4);
  const first = a.units.find(u => u.provider === 'openai' && u.model === 'model-one');
  assert.equal(first.tokens.cachedInputTokens.total,null);
  assert.equal(first.tokens.inputTokens.total,'0');
  assert.ok(a.units.filter(u => u !== first).every(u => u.tokens.inputTokens.total === null));
  assert.ok(!a.evidence.some(row => row.basis === 'private'));
  const huge = inspect(answer({attrs:[input(Number.MAX_SAFE_INTEGER)]}),span(2,'chat',{attrs:[input(2)]}));
  assert.equal(huge.units[0].tokens.inputTokens.total,'9007199254740993');
});

test('a named linked retry and a matching read are separate observations, without exporting arguments', () => {
  const read = [text('gen_ai.tool.name','read_file'),text('gen_ai.tool.call.arguments','{"path":"private"}')];
  const failed = tool(2,{to:15,status:2,attrs:read});
  const retry = tool(3,{from:20,to:40,attrs:read});
  retry.links = [{traceId:failed.traceId, spanId:failed.spanId}];
  const a = inspect(answer(),failed,retry,tool(4,{attrs:read,provider:'anthropic'}),tool(5,{attrs:[],status:0}));
  assert.deepEqual([a.retries,a.labelled,a.repeated,a.readable],[1,3,1,3]);
  assert.equal(a.evidence.filter(r => r.read).length,2);
  assert.deepEqual([a.known,a.calls],[4,5]);
  assert.equal(a.evidence.find(row => row.spanId === key(3)).retry,true);
  assert.ok(!a.evidence.some(r => r.input || r.answer || r.prompt));
  retry.startTimeUnixNano = timing(2);
  assert.equal(inspect(answer(),failed,retry).retries,0);
});

test('a missing end, broken lineage or invalid nesting prevents an elapsed claim', () => {
  const missing = tool(2,{parent:1});
  delete missing.endTimeUnixNano;
  assert.equal(inspect(answer(),missing).toolSum,null);
  for (const row of [missing,tool(2,{parent:99}),tool(2,{parent:1,to:11000}),tool(2,{parent:2})]) {
    assert.equal(inspect(answer(),row).elapsed,null);
  }
});

test('ungraded or mixed tasks and inherited answer traces never qualify for a paired comparison', () => {
  const draft = prepare([answer(),candidate(),span(5,'chat')]);
  draft.book.save(draft.b.key, {...rule,version:'B',rubric:'v2'});
  assert.equal(draft.report().eligible.length,0);
  draft.book.save(draft.b.key, {...rule,version:'B'});
  draft.book.save(draft.records.spans[2].key, {...rule,version:'A',task:'other'});
  assert.equal(draft.report().eligible.length,0);
  draft.book.remove(draft.b.key);
  draft.book.save(draft.records.spans[2].key, {...rule,version:'B'});
  assert.equal(draft.report().eligible.length,0);
  for (const value of ['inherited','replayed','private-invalid']) {
    const r = prepare([answer({attrs:[origin(value)]}),candidate()]).report();
    assert.deepEqual([r.eligible.length,r.gaps.length],[0,1]);
  }
  const incomplete = candidate();
  incomplete.attributes = incomplete.attributes.filter(a => a.key !== 'gen_ai.output.messages');
  assert.equal(prepare([answer(),incomplete]).report().gaps[0].reason,'Ungraded pair');
});

test('nested tool wrappers and missing parents do not contribute repeated failures and durations', () => {
  const a = inspect(answer(), tool(2,{status:2}), tool(3,{parent:2,status:2,to:500}),
    span(4,'chat',{parent:9,attrs:[input(12)]}));
  assert.equal(a.tools,1);
  assert.equal(a.toolSum,500000000n);
  assert.equal(a.errors,1);
  assert.equal(a.skipped,1);
  assert.equal(a.elapsed,null);
  assert.deepEqual(a.units[0].tokens.inputTokens,{available:0,total:null});
});

test('conflicting clock declarations preserve local durations without comparing across clocks', () => {
  const clock = value => text('agentview.clock.domain',value);
  const name = text('gen_ai.tool.name','read_file');
  const failed = tool(2,{status:2,to:20,attrs:[name,clock('a')]});
  const retry = tool(3,{from:20,to:40,attrs:[name,clock('b')]});
  retry.links = [{traceId:failed.traceId, spanId:failed.spanId}];
  const run = inspect(answer(),failed,retry);
  assert.equal(run.elapsed,null);
  assert.equal(run.retries,0);
  assert.equal(run.toolSum,40000000n);
  assert.match(run.evidence[0].timeGap,/clock/);
});
