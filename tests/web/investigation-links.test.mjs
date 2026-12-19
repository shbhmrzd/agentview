import test from 'node:test';
import assert from 'node:assert/strict';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {resolveSessionLinks} from '../../internal/dashboard/web/investigation-links.mjs';

const traceId = 'a'.repeat(32);
const attr = (key,stringValue) => ({key,value:{stringValue}});
const source = agent => attr('agentview.source',agent);
const session = id => attr('gen_ai.conversation.id',id);
const tool = attr('gen_ai.operation.name','execute_tool');
const call = attr('gen_ai.tool.call.id','private-call');
const scope = source('codex'), identity = session('private-ID');
const declared = [scope,identity,tool,call];
const span = (n,attributes) => ({
  traceId,spanId:n.toString(16).padStart(16,'0'),attributes,
  startTimeUnixNano:'1000000',endTimeUnixNano:'2000000'
});
const file = (...spans) => JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]});
const read = (...spans) => parseOTLP(file(...spans),{includeSessionRefs:true}).spans;
const codex = Object.freeze({id:'file-a', agent:'codex', session_id:'private-ID', status:'watching'});
const claude = Object.freeze({...codex, id:'file-b', agent:'claude'});

test('session references require a separate explicit opt-in, even with content enabled', () => {
  const text = file(span(1,[...declared,attr('gen_ai.tool.call.arguments','private-content')]));
  for (const opts of [{}, {includeSessionRefs:'true'}, {includeContent:true}]) {
    const parsed = parseOTLP(text,opts);
    assert.equal(Object.hasOwn(parsed.spans[0],'sessionRef'),false);
    assert.doesNotMatch(JSON.stringify(parsed),/private-ID|private-call/);
  }
  const parsed = parseOTLP(text,{includeSessionRefs:true});
  assert.deepEqual(parsed.spans[0].sessionRef,{source:'codex',sessionID:'private-ID',callID:'private-call'});
  assert.doesNotMatch(JSON.stringify(parsed), /private-content/);
});

test('exact agent and conversation keys bind tool searches even when providers share IDs', () => {
  const spans = read(
    span(1,[...declared,attr('gen_ai.provider.name','anthropic')]),
    span(2,[source('claude'),identity,tool,call]),
    span(3,[source('rovo'),identity]),
    span(4,[source('copilot'),identity])
  );
  const sessions = [claude,codex,{...claude,id:'r',agent:'rovo'},{...codex,id:'p',agent:'copilot'}];
  const links = resolveSessionLinks(spans,sessions);
  assert.deepEqual(links.map(link => link.span),spans);
  assert.deepEqual(links.map(link => link.session.id),['file-a','file-b','r','p']);
  assert.deepEqual(links.map(link => link.callID),['private-call','private-call','','']);
  assert.ok(links.every(link => link.status === 'linked'));
  assert.deepEqual(resolveSessionLinks(spans,[...sessions].reverse()),links);
});

test('provider labels, raw paths, group IDs and parent links never supply a missing declaration', () => {
  const raw = file(
    span(1,[identity,attr('gen_ai.provider.name','codex'),tool,call]),
    span(2,[scope,session('file-a')]),
    span(3,[scope,session('group')]),
    {...span(4,[tool,call]),parentSpanId:span(1).spanId},
    span(5,[scope,session('private-id')])
  );
  const doc = JSON.parse(raw);
  doc.resourceSpans[0].resource = {attributes:declared};
  doc.resourceSpans[0].scopeSpans[0].scope = {attributes:declared};
  const {spans} = parseOTLP(JSON.stringify(doc),{includeSessionRefs:true});
  const links = resolveSessionLinks(spans,[{...codex,group_id:'group'}]);
  assert.deepEqual(links.map(link => link.status),['unscoped','missing','missing','unlinked','missing']);
  assert.ok(links.every(link => link.session === null && link.callID === ''));
  assert.doesNotMatch(JSON.stringify(links), /private-call/);
});

test('a file hash, empty owner and non-string fields cannot stand in for a native session', () => {
  const spans = read(span(1,declared),span(2,[scope,session('123')]));
  const sessions = [
    null, {id:'private-ID',agent:'codex',session_id:''}, {...codex,agent:['codex']},
    {...codex,session_id:123}, {...codex,id:null},
  ];
  const links = resolveSessionLinks(spans,sessions);
  assert.deepEqual(links.map(link => link.status),['missing','missing']);
  assert.ok(links.every(link => link.session === null && link.callID === ''));
});

test('duplicate sources remain ambiguous including unavailable copies and shared Claude subagent IDs', () => {
  const child = {...claude,id:'file-c',context:{agent_id:'worker',parent_thread_id:claude.session_id}};
  const duplicate = {...codex,id:'file-d',status:'unavailable'};
  const sessions = [claude,codex,child,duplicate];
  const spans = read(span(1,declared),span(2,[source('claude'),identity]));
  for (const link of resolveSessionLinks(spans,sessions)) {
    assert.equal(link.status,'ambiguous');
    assert.equal(link.session,null);
    assert.equal(link.callID,'');
  }
  assert.deepEqual(resolveSessionLinks(spans,[...sessions].reverse()),resolveSessionLinks(spans,sessions));
  for (const status of ['unavailable','degraded','indexing',undefined]) {
    const [link] = resolveSessionLinks(spans,[{...codex,status}]);
    assert.equal(link.status,'missing');
    assert.equal(link.callID,'');
  }
});

test('malformed, repeated and clipped declarations never fall back to a partial match', () => {
  const bad = [
    [...declared,scope], [...declared,identity], [...declared,tool], [...declared,call],
    [...declared,source('claude')], [scope,identity,call], [source('openai'),identity], [scope],
    [scope,identity,{key:tool.key,value:{stringValue:'execute_tool',intValue:1}},call],
    [scope,identity,tool,{key:call.key,value:{intValue:'1'}}],
    [scope,{key:identity.key,value:{stringValue:'private-ID',boolValue:true}}],
  ];
  for (const id of ['', ' ', 'u 1', 'UNKNOWN', '[redacted]', 'null', '0', 'a...z', 'a…z', 'x\n', 'x'.repeat(257)]) {
    bad.push([scope,session(id),tool,call],[scope,identity,tool,attr(call.key,id)]);
  }
  const inputs = bad.map((attributes,i) => span(i+1,attributes));
  inputs.push({...span(inputs.length+1,declared),droppedAttributesCount:1});
  const result = parseOTLP(file(...inputs),{includeSessionRefs:true});
  assert.equal(result.spans.length,inputs.length);
  for (const link of resolveSessionLinks(result.spans,[codex])) {
    assert.equal(link.status,'invalid',link.span.source);
    assert.equal(link.callID,'');
    assert.equal(link.session,null);
  }
  assert.doesNotMatch(JSON.stringify(result), /private-ID|private-call|redacted/);
});

test('identical exports collapse while conflicting declarations exclude the span', () => {
  const original = span(1,declared);
  const changed = span(1,[source('claude'),identity,tool,call]);
  const copies = read(original,original);
  assert.equal(copies.length,1);
  assert.equal(resolveSessionLinks(copies,[codex])[0].status,'linked');
  for (const records of [[original,changed],[changed,original]]) {
    const parsed = parseOTLP(file(...records),{includeSessionRefs:true});
    assert.equal(parsed.omitted,2);
    assert.deepEqual(parsed.spans,[]);
    assert.doesNotMatch(JSON.stringify(parsed), /private-ID|private-call/);
  }
});
