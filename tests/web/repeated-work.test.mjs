import assert from 'node:assert/strict';
import test from 'node:test';
import {analyzeRepeatedWork, compactionEvidence} from '../../internal/dashboard/web/repeated-work.mjs';

const source = {kind:'jsonl', reader_id:'reader', path:'/synthetic', generation:1};
const request = (id, tool = 'exec_command', content = '{"cmd":"go test ./..."}') => ({
  kind:'tool.requested', call_id:id, id:'request-' + id, tool, captured:true, content, correlation_status:'pending',
});
const result = (id, status = 'unknown') => ({
  kind:'tool.result', call_id:id, request:{id:'request-' + id, call_id:id, clipped:true},
  correlation_status:'paired', outcome:{status},
});
const reply = (...ids) => ({kind:'message.assistant', preceding_calls:ids});
const history = events => events.map((e, i) => Object.freeze({source:{...source, offset:100*i}, id:'e'+i, ...e}));
const analyze = (events, options) => analyzeRepeatedWork(history(events), {includeContent:true, ...options});

test('a compaction compares only adjacent segments and links the closest exact requests', () => {
  const marker = {kind:'context.compacted'}, user = {kind:'message.user'}, usage = {kind:'usage.snapshot'};
  const events = history([
    user, request('old','Read'), marker, user, usage, user, request('a'), request('b'), result('b','failure'),
    marker, request('c'), result('c','success'), request('d'), request('new','Read'), usage, usage,
    {...marker, partial_record:true}, user, request('later'),
  ]);
  const report = analyzeRepeatedWork(events, {includeContent:true, partial:true});
  const audit = compactionEvidence(events,report,9);
  assert.deepEqual(audit.before,{user:5,usage:4});
  assert.deepEqual(audit.after,{user:null,usage:14});
  assert.equal(audit.matches.length,1);
  const [{before,after}] = audit.matches;
  assert.deepEqual([before.request,before.result,before.outcome],[7,8,'failure']);
  assert.deepEqual([after.request,after.result,after.outcome],[10,11,'success']);
  assert.equal(compactionEvidence(events,report,7),null);
  assert.equal(compactionEvidence(events.slice(1),report,9),null);
  assert.doesNotMatch(JSON.stringify(audit), /go test|request-b/);
});

test('a changed argument is not a match and duplicate results stay unavailable across a marker', () => {
  const events = history([request('a'), result('a','failure'), request('x','Read','file1'),
    {kind:'context.compacted'}, request('y','Read','file2'), request('b'), result('a','success')]);
  const report = analyzeRepeatedWork(events,{includeContent:true});
  const {matches} = compactionEvidence(events,report,3);
  assert.equal(matches.length,1);
  assert.equal(matches[0].before.result,null);
  assert.equal(matches[0].after.result,null);
  assert.match(matches[0].before.gap,/Reused/);
  assert.equal(matches[0].after.retryCandidate,false);
});

test('metadata-only compactions keep index zero, empty segments and no payload matches', () => {
  const marker = {kind:'context.compacted'};
  const events = history([{kind:'message.user'},request('a'),marker,marker,request('b'),marker]);
  const report = analyzeRepeatedWork(events);
  assert.deepEqual(compactionEvidence(events,report,2), {
    before:{user:0,usage:null}, after:{user:null,usage:null}, matches:[],
  });
  assert.deepEqual(compactionEvidence(events,report,5).after,{user:null,usage:null});
  assert.deepEqual(compactionEvidence(events,report,3).matches,[]);
});

test('a failed command followed by the same request is a candidate with links in source order', () => {
  const events = history([
    request('a'), result('a', 'failure'), reply('a'), {kind:'message.user'}, {kind:'context.compacted'},
    request('b'), result('b', 'success'), reply('b'), request('c'),
  ]);
  const report = analyzeRepeatedWork(events, {includeContent:true});
  assert.equal(report.analyzed, 9);
  assert.deepEqual(report.compactions, [4]);
  assert.equal(report.groups.length, 1);
  const {kind, tool, occurrences} = report.groups[0];
  assert.equal(kind, 'command');
  assert.equal(tool, 'exec_command');
  const [first, second, third] = occurrences;
  assert.deepEqual(first, {request:0, result:1, reply:2, outcome:'failure', gap:'', retryCandidate:false, between:null});
  assert.deepEqual(second, {request:5, result:6, reply:7, outcome:'success', gap:'', retryCandidate:true, between:{start:1,end:5}});
  assert.deepEqual(events.slice(second.between.start, second.between.end).map(e => e.kind),
    ['tool.result','message.assistant','message.user','context.compacted']);
  assert.equal(third.retryCandidate, false);
  assert.equal(third.outcome, 'unknown');
  assert.equal(third.result, null);
  assert.match(third.gap, /No result/);
  assert.doesNotMatch(JSON.stringify(report), /go test|request-a/);
});

test('concurrent reads keep verified out-of-order results and a shared following reply', () => {
  const read = id => request(id, 'Read', '{"file_path":"retry.go","offset":1}');
  const {groups} = analyze([
    read('a'), read('b'), result('b'), result('a', 'failure'), reply('b', 'a'),
    request('c', 'Read', '{"file_path":"retry.go","offset":2}'),
    request('d', 'read_file', read('a').content),
  ]);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].kind, 'file read');
  assert.deepEqual(groups[0].occurrences.map(o => [o.result, o.reply, o.retryCandidate]), [[3,4,false], [2,4,false]]);
});

test('lowercase bash is a command only for saved response tool calls', () => {
  const events = history([request('a', 'bash'), request('b', 'bash')]);
  const saved = events.map((e, item_index) => ({
    ...e, source:{kind:'snapshot', path:'/synthetic', generation:1, revision:'one', item_index},
  }));
  const calls = rows => rows.map(e => ({...e, native_type:'response:tool-call'}));
  const kind = rows => analyzeRepeatedWork(rows, {includeContent:true}).groups[0].kind;
  assert.equal(kind(calls(saved)), 'command');
  assert.equal(kind(saved), 'tool');
  assert.equal(kind(calls(events)), 'tool');
});

test('changed arguments, formatting, duplicate JSON keys and tool names stay distinct', () => {
  const {groups} = analyze([
    request('a', 'Bash', '{"command":"test"}'), request('b', 'Bash', '{"command":"make","command":"test"}'),
    request('c', 'Bash', '{ "command":"test"}'), request('d', 'Bash', '{"command":"make"}'),
    request('e', 'bash', '{"command":"test"}'),
  ]);
  assert.deepEqual(groups, []);
});

test('neither metadata mode nor hidden and partial payloads can produce exact findings', () => {
  const sensitive = {kind:'tool.requested', tool:'Bash', get content() { throw Error('accessed content'); }};
  const events = history([request('a'), request('b'), {kind:'context.compacted'}]);
  const report = analyzeRepeatedWork(events.map(e => e.kind === 'tool.requested' ? Object.assign(Object.create(sensitive), {source:e.source,id:e.id}) : e));
  assert.equal(report.unavailable, 2);
  assert.deepEqual(report.compactions, [2]);
  assert.deepEqual(report.groups, []);
  assert.match(report.warnings.join(' '), /include-content/);
  const variants = [{captured:false}, {clipped:true}, {partial_record:true}, {content:''},
    {content:' '}, {content:'null'}, {content:undefined}, {content:'x'.repeat(262145)}, {tool:''}];
  const hidden = analyze(variants.map((attrs,i) => ({...request(i), ...attrs})));
  assert.deepEqual(hidden.groups, []);
  assert.equal(hidden.unavailable, variants.length);
  assert.ok(hidden.warnings.length);
});

test('late duplicates, ambiguous correlations and changed occurrence links invalidate evidence', () => {
  for (const body of [
    [result('a','failure'), reply('a'), result('a')],
    [result('a','failure'), reply('a'), {...request('a'), id:'other', captured:false}],
    [{...result('a','failure'), correlation_status:'evicted'}],
    [{...result('a','failure'), request:{id:'other', call_id:'a'}}],
  ]) {
    const {groups} = analyze([request('a'), ...body, request('b')]);
    const [a,b] = groups[0].occurrences;
    assert.deepEqual([a.result, a.reply, a.outcome, b.retryCandidate], [null, null, 'unknown', false]);
    assert.ok(a.gap);
  }
});

test('reply chronology needs preceding_calls and never matches prose', () => {
  const events = [request('a'), result('a'), {...reply('other'), content:'retry a'}, request('b'), result('b'), reply('b'), reply('b')];
  for (const item of analyze(events).groups[0].occurrences) {
    assert.equal(item.reply, null);
    assert.ok(item.gap);
    assert.equal(item.retryCandidate, false);
  }
});

test('one reader and ordered unique occurrences are required for comparisons', () => {
  for (const change of [{path:'other'}, {reader_id:'next'}, {generation:2}, {offset:-1}]) {
    const report = analyze([request('a'), {...request('b'), source:{...source, ...change}}]);
    assert.equal(report.analyzed, 0);
    assert.ok(report.warnings.length);
  }
  assert.equal(analyze([request('a'), request('a')]).analyzed, 0);
  assert.equal(analyze([request('a'), {...request('b'), source:{...source,offset:0}}]).groups.length, 1);
  assert.equal(analyzeRepeatedWork(Array(10001)).analyzed, 0);
});

test('snapshot revisions cannot be mixed and partial compaction markers stay visible', () => {
  const snapshot = (id, i, revision) => ({...request(id), source:{kind:'snapshot', path:'context.json', generation:1, revision, item_index:i}});
  const first = snapshot('a', 0, 'r1');
  assert.equal(analyze([first, snapshot('b', 2, 'r2')]).analyzed, 0);
  const saved = analyze([first, snapshot('b', 2, 'r1')]);
  assert.equal(saved.groups.length, 1);
  assert.match(saved.warnings.join(' '), /snapshot/);
  const clipped = analyze([{kind:'context.compacted', partial_record:true}], {partial:true});
  assert.deepEqual(clipped.compactions, [0]);
  assert.match(clipped.warnings.join(' '), /partial record/);
  assert.match(clipped.warnings.join(' '), /Coverage is partial/);
});
