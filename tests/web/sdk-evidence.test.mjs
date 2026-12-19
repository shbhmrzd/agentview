import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';

const fixture = readFileSync(new URL('../../examples/openai-agents/fixture.json',import.meta.url), 'utf8');
const sample = () => JSON.parse(fixture).resourceSpans[0].scopeSpans[0];
const parse = (...scopeSpans) => parseOTLP(JSON.stringify({resourceSpans:[{scopeSpans}]}));
const attr = (key, stringValue) => ({key, value:{stringValue}});
const set = (row, key, value) => { row.attributes.find(a => a.key === key).value.stringValue = value; };

test('SDK fixture preserves original identities, nested work and failed tools without inferring handoff delivery', () => {
  const {spans, warnings, omitted} = parseOTLP(fixture);
  assert.deepEqual([warnings,omitted], [[],0]);
  const {rows, timing} = analyzeTrace(spans);
  assert.deepEqual(rows.map(s => s.operation), ['invoke_agent','execute_tool','handoff','invoke_agent','generate_content']);
  assert.deepEqual(rows.map(s => s.depth), [0,1,1,1,2]);
  assert.deepEqual(rows.map(s => s.status), ['unset','error','unset','unset','unset']);
  assert.equal(timing.toolTimed, 1);
  const [root, tool, handoff, nested, model] = rows;
  assert.deepEqual(tool.sdk, {version:'0.13.4', kind:'function', state:'error',
    traceId:'trace_' + root.traceId, spanId:'span_000000000000000000000002', parentId:root.sdk.spanId});
  assert.equal(handoff.parentKey, root.key);
  assert.equal(nested.parentKey, root.key);
  assert.equal(model.parentKey, nested.key);
  assert.ok(rows.every(s => !s.links.length && s.provider === 'unknown' && !s.sessionRef));
});

test('SDK content opt-in reveals only a permitted tool label, never raw content or invented native-session links', () => {
  const group = sample(), tool = group.spans[1];
  tool.name = tool.status.message = 'private';
  tool.attributes.push(attr('gen_ai.tool.name','read_log'), attr('gen_ai.provider.name','openai'),
    attr('gen_ai.tool.call.arguments','private'), attr('gen_ai.tool.call.result','private'),
    attr('agentview.source','codex'), attr('gen_ai.conversation.id','private'));
  const text = JSON.stringify({resourceSpans:[{scopeSpans:[group]}]});
  assert.doesNotMatch(JSON.stringify(parseOTLP(text,{includeContent:'true'})), /private|read_log/);
  const projected = parseOTLP(text, {includeContent:true, includeSessionRefs:true});
  assert.match(projected.warnings.join(' '), /outside/);
  assert.doesNotMatch(JSON.stringify(projected), /private/);
  assert.equal(projected.spans[1].tool, 'read_log');
  assert.equal(projected.spans[1].provider, 'unknown');
  assert.equal(projected.spans[1].sessionRef, undefined);
  set(tool, 'gen_ai.tool.name', '<private>');
  assert.equal(parse(group).omitted, 1);
});

test('unknown scope, altered version, malformed IDs and ambiguous attributes cannot fall back to ordinary OTLP', () => {
  for (const change of [
    (s,g) => { delete g.scope; }, (s,g) => { g.scope.version = '2'; },
    s => set(s,'agentview.sdk.version','0.13.5'),
    s => set(s,'agentview.sdk.span_id','span_' + '0'.repeat(24)),
    s => set(s,'agentview.sdk.span_id','span_' + 'A'.repeat(24)),
    s => set(s,'agentview.sdk.trace_id','trace_' + 'a'.repeat(32)),
    s => set(s,'agentview.sdk.parent_id','private'),
    s => { delete s.parentSpanId; },
    s => { s.attributes.push(attr('agentview.sdk.kind','function')); },
    s => { s.attributes[0].value.intValue = 1; },
    s => set(s,'agentview.sdk.kind','private'),
    s => set(s,'gen_ai.operation.name','handoff'),
    s => { s.status.code = 1; },
    s => { s.links = [{traceId:s.traceId,spanId:s.parentSpanId}]; },
  ]) {
    const group = sample(), tool = group.spans[1];
    group.spans = [tool];
    change(tool, group);
    const result = parse(group);
    assert.deepEqual([result.spans.length,result.omitted], [0,1]);
    assert.match(result.warnings.join(' '), /SDK/);
    assert.doesNotMatch(JSON.stringify(result), /private/);
  }
});

test('SDK duplicates include scope version and original records in their comparison', () => {
  const group = sample(), copy = sample();
  assert.equal(parse(group, copy).duplicates, 5);
  copy.scope.version = '2';
  for (const result of [parse(group,copy), parse(copy,group)]) {
    assert.deepEqual([result.spans.length,result.duplicates,result.omitted], [0,0,10]);
    assert.match(result.warnings.join(' '), /Conflicting/);
  }
});

test('incomplete, unsupported and conflicting SDK callbacks retain gaps, not synthetic success', () => {
  const group = sample(), [root,, handoff, child, model] = group.spans;
  delete handoff.endTimeUnixNano;
  set(handoff, 'agentview.sdk.state', 'incomplete');
  set(model, 'agentview.sdk.kind', 'response');
  for (const row of [root,child]) {
    set(row, 'agentview.sdk.kind', 'unsupported');
    set(row, 'gen_ai.operation.name', 'unsupported');
  }
  delete root.startTimeUnixNano;
  delete root.endTimeUnixNano;
  set(root, 'agentview.sdk.state', 'conflict');
  const {spans, warnings} = parse(group);
  assert.deepEqual(spans.map(s => s.sdk.kind), ['unsupported','function','handoff','unsupported','response']);
  assert.equal(spans[2].end, null);
  assert.equal(spans[2].status, 'unset');
  assert.equal(spans[4].operation, 'generate_content');
  for (const gap of ['Incomplete SDK','Unsupported SDK','Conflicting SDK']) assert.match(warnings.join(' '), new RegExp(gap));
});

test('SDK aliases map in both directions, including absent parents, within each trace', () => {
  const a = sample(), b = sample();
  for (const s of b.spans) {
    s.traceId = '2'.repeat(32);
    set(s,'agentview.sdk.trace_id','trace_' + s.traceId);
  }
  const missing = a.spans.shift();
  assert.equal(parse(a,b).spans.length,9);
  assert.equal(analyzeTrace(parse(a).spans).rows[0].relation, 'missing');
  const bad = a.spans[1];
  set(bad, 'agentview.sdk.parent_id', 'span_' + 'a'.repeat(24));
  const result = parse(a,b);
  assert.equal(result.omitted, 4);
  assert.deepEqual(result.spans.map(s => s.key), parse(b).spans.map(s => s.key));
  assert.match(result.warnings.join(' '), /conflicting SDK aliases/);
  const c = sample();
  set(c.spans[2], 'agentview.sdk.span_id', 'span_000000000000000000000002');
  assert.equal(parse(c).omitted, 5);
  const generic = {traceId:missing.traceId, spanId:missing.spanId};
  a.spans = [a.spans[0]];
  assert.equal(parse(a,{spans:[generic]}).omitted,2);
  generic.links = [{traceId:missing.traceId, spanId:a.spans[0].spanId}];
  generic.traceId = '3'.repeat(32);
  const external = parse(a,{spans:[generic]});
  assert.deepEqual(external.spans.at(-1).links, []);
  assert.match(external.warnings.join(' '), /External links/);
});
