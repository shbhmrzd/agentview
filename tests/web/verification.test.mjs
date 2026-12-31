import test from 'node:test';
import assert from 'node:assert/strict';
import {checkState, verificationReport} from '../../internal/dashboard/web/verification.mjs';

const session = {agent:'codex', session_id:'demo', path:'/demo', status:'watching', capture_mode:'file_observation'};
const request = (id, cmd = 'go test ./...', workdir = '/project') => ({
  id, call_id:id, kind:'tool.requested', native_type:'response_item:function_call',
  tool:'exec_command', correlation_status:'pending', captured:true, content:JSON.stringify({cmd, workdir}),
});
const edit = id => ({...request(id), tool:'apply_patch', native_type:'response_item:custom_tool_call',
  content:'*** Begin Patch\n*** Update File: file.go\n*** End Patch'});
const ok = 'ok  demo/pkg  0.104s';
function result(r, code = 0, output = code ? 'FAIL  demo/pkg  0.004s' : ok) {
  return {kind:'tool.result', id:r.id+'-result', tool:r.tool, call_id:r.call_id,
    native_type:r.native_type+'_output', request:{id:r.id, call_id:r.call_id}, correlation_status:'paired',
    captured:true, content:JSON.stringify({exit_code:code, output}),
    outcome:{status:code ? 'failure' : 'success', exit_code:code, basis:'recorded_process_exit; not overall task outcome'}};
}
function history(rows, fields = {}) {
  const events = rows.map((e,i) => ({...e, source:{kind:'jsonl', reader_id:'cursor', generation:1, path:'/demo', offset:i*25}}));
  return {session, events, ...fields};
}
const report = (rows, extra) => verificationReport(history(rows, extra), {includeContent:true});
const statuses = rows => report(rows).items.map(item => item.status);
const indices = item => item.links.map(link => link.index);

test('only a fresh package ok and a supported success establish passing evidence', () => {
  const c = request('first');
  for (const [output,state] of [
    [ok, 'passed'], ['ok  p  (cached)', 'cached'], ['?  p  [no test files]', 'empty'],
    ['ok  p  0.004s [no tests to run]', 'empty'], ['done', 'unknown'],
    [ok+'\nFAIL  p  0.002s', 'unknown'], ['ok  p  (cached)\n'+ok, 'passed'],
  ]) {
    const {checks,items} = report([c, result(c,0,output)]);
    assert.equal(checkState(checks[0]), state);
    assert.equal(items[0].status, state);
    assert.deepEqual(indices(items[0]), [0,1]);
  }
  assert.equal(checkState(report([c, result(c,1,ok)]).checks[0]), 'failed');
  assert.deepEqual(statuses([c, {...result(c), clipped:true}]), ['unknown']);
  assert.deepEqual(statuses([c, {...result(c), outcome:{status:'success', basis:'unknown'}}]), ['unknown']);
});

test('same-command reruns require a later request and keep exact record links', () => {
  const a = request('a'), b = request('b');
  const failed = [a,result(a,1)];
  assert.deepEqual(statuses(failed), ['no_retry']);
  for (const [outcome,status] of [[result(b),'retry_passed'], [result(b,1),'retry_failed'],
    [result(b,0,'ok  p  (cached)'),'retry_unknown'], [result(b,0,'?  p  [no test files]'),'retry_unknown']]) {
    const {items} = report([...failed,b,outcome]);
    assert.deepEqual(items.map(item => item.status), [status]);
    assert.deepEqual(indices(items[0]), [0,1,2,3]);
  }
  const {items} = report([...failed,b]);
  assert.equal(items[0].status,'retry_unknown');
  assert.deepEqual(indices(items[0]), [0,1,2]);
  const c = request('c');
  const chain = report([a,result(a,1),b,result(b,1),c,result(c)]);
  assert.deepEqual(chain.items.map(item => item.status), ['retry_passed']);
  assert.deepEqual(indices(chain.items[0]), [0,1,2,3,4,5]);
});

test('a matching check across a task boundary is evidence, not a successful retry', () => {
  const a = request('a'), b = request('b'), c = request('c');
  for (const kind of ['message.user','context.compacted','turn.started','turn.ended','turn.interrupted','agent.message']) {
    const marker = {kind,id:'marker'};
    const rows = [a,result(a,1),marker,b,result(b)];
    const [item] = report(rows).items;
    assert.equal(item.status,'retry_boundary',kind);
    assert.deepEqual(indices(item),[0,1,2,3,4]);
    assert.equal(item.tone,'warning');
    assert.match(item.detail,/passing test/);
    assert.deepEqual(statuses([a,result(a,1),marker,b,result(b,1),c,result(c)]),['retry_boundary','retry_passed']);
    assert.deepEqual(statuses([a,result(a,1),b,result(b,1),marker,c,result(c)]),['retry_boundary']);
    assert.deepEqual(statuses([a,result(a),marker,edit('x'),result(edit('x')),b,result(b)]),['edit_rechecked']);
    assert.deepEqual(report(rows,{partial:true}).items.map(i => i.status),['partial','partial']);
    assert.deepEqual(verificationReport(history(rows)).items,[]);
  }
  const turns = report([{...a,turn_id:'one'},result(a,1),{...b,turn_id:'two'},result(b)]);
  assert.equal(turns.items[0].status,'retry_boundary');
  assert.deepEqual(indices(turns.items[0]),[0,1,2,3]);
  const marker = {kind:'message.user',id:'task'};
  const other = request('other','go test ./...','/other');
  assert.deepEqual(statuses([a,result(a,1),marker,other,result(other)]),['no_retry','passed']);
  assert.deepEqual(statuses([marker,a,result(a,1),b,result(b)]),['retry_passed']);
  const incomplete = report([a,result(a,1),marker,b]).items[0];
  assert.equal(incomplete.status,'retry_boundary');
  assert.deepEqual(indices(incomplete),[0,1,2,3]);
  assert.match(incomplete.detail,/No result/);
});

test('a request spanning a prompt or sharing its record cannot establish retry order', () => {
  const a = request('a'), b = request('b'), marker = {kind:'message.user',id:'prompt'};
  for (const rows of [[a,marker,result(a,1),b,result(b)],[a,result(a,1),b,marker,result(b)]]) {
    const [item] = report(rows).items;
    assert.equal(item.status,'retry_boundary');
    assert.match(item.title,/uncertain/i);
  }
  const rows = history([marker,a,result(a,1),b,result(b)]);
  rows.events[1].source.offset = rows.events[0].source.offset;
  const [item] = verificationReport(rows,{includeContent:true}).items;
  assert.equal(item.status,'retry_boundary');
  assert.match(item.title,/uncertain/i);
  const trailing = history([a,result(a,1),b,result(b),marker]);
  trailing.events[4].source.offset = trailing.events[3].source.offset;
  const [last] = verificationReport(trailing,{includeContent:true}).items;
  assert.match(last.title,/uncertain/i);
  assert.deepEqual(indices(last),[0,1,2,3,4]);
});

test('a different directory or narrower check cannot recover or refresh a broad check', () => {
  const a = request('a'), b = edit('b'), narrow = request('n','go test -run One ./pkg'),
    other = request('o','go test ./...','/elsewhere'), c = request('c');
  const unrelated = [narrow,result(narrow),other,result(other)];
  assert.deepEqual(statuses([a,result(a,1),...unrelated]), ['no_retry','passed','passed']);
  const changed = [a,result(a),b,result(b),...unrelated];
  const stale = report(changed).items[0];
  assert.equal(stale.status, 'edit_after_pass');
  assert.deepEqual(indices(stale), [0,1,2,3]);
  const rerun = report([...changed,c,result(c)]).items[0];
  assert.equal(rerun.status,'edit_rechecked');
  assert.deepEqual(indices(rerun), [0,1,2,3,8,9]);
  assert.ok(statuses([...changed,c,result(c,1)]).includes('edit_unverified'));
  assert.ok(statuses([...changed,c,result(c,0,'ok  p  (cached)')]).includes('edit_unverified'));
});

test('compare with the latest accepted edit, excluding failed and unconfirmed edits', () => {
  const a = request('a'), b = edit('b'), c = edit('c'), d = request('d');
  const base = [a,result(a),b];
  const only = report([b,result(b),c,result(c)]).items;
  assert.deepEqual(only.map(item => item.status), ['edit_without_check']);
  assert.deepEqual(indices(only[0]), [2,3]);
  assert.deepEqual(report([b,result(b)], {partial:true}).items.map(item => item.status), ['partial']);
  assert.deepEqual(statuses([...base,result(b,1)]), ['edit_failed','passed']);
  assert.equal(statuses(base)[0], 'edit_unknown');
  const {items} = report([...base,result(b),d,result(d),c,result(c)]);
  assert.deepEqual(items.map(i => i.status), ['edit_after_pass']);
  assert.deepEqual(indices(items[0]), [4,5,6,7]);
});

test('overlapping requests, unfinished edits and duplicate IDs cannot establish recovery', () => {
  const a = request('a'), b = request('b'), c = edit('c'), d = request('d');
  for (const rows of [[a,b,result(a,1),result(b)], [a,b,result(b,1),d,result(d),result(a)],
    [c,a,result(a),result(c)], [a,c,result(c),result(a)], [c,a,result(a)]]) {
    const {items} = report(rows);
    assert.ok(items.some(item => item.status === 'overlap'));
    assert.ok(items.every(item => item.tone !== 'positive'));
  }
  assert.deepEqual(statuses([a,result(a),{...result(a),id:'duplicate'}]), ['unknown']);
});

test('partial evidence is neutral, hidden content and unsupported commands yield no findings', () => {
  const a = request('a'), b = request('b');
  const rows = [a,result(a,1),b,result(b)];
  const partial = report(rows, {partial:true});
  assert.ok(partial.gaps.length);
  assert.deepEqual(partial.items.map(indices), [[0,1], [2,3]]);
  assert.ok(partial.items.every(item => item.status === 'partial' && item.tone === 'neutral'));
  assert.deepEqual(report(rows, {session:{...session,status:'unavailable'}}).items, []);
  const shell = request('shell','go test ./... && echo done');
  const skipped = report([shell,result(shell)]);
  assert.equal(skipped.skipped, 1);
  assert.deepEqual(skipped.items, []);
  const input = history(rows);
  for (const e of input.events) Object.defineProperty(e, 'content', {get() {throw Error('metadata content read');}});
  assert.deepEqual(verificationReport(input).items, []);
});

test('Claude uses native outcome flags without inferring a directory or an edit from prose', () => {
  const a = {...request('a'), native_type:'assistant', tool:'Bash', content:'{"command":"go test"}'};
  const r = {...result(a), native_type:'user', content:ok, outcome:{status:'success',basis:'native_is_error'}};
  const {items} = report([a,r], {session:{...session,agent:'claude'}});
  assert.equal(items[0].status,'passed');
  assert.match(items[0].detail, /Directory unspecified/);
});

test('a contradictory failure marker defeats an apparent package success', () => {
  const a = request('a');
  for (const line of ['FAIL', 'FAIL\tq [build failed]', 'FAIL q [setup failed]', '--- FAIL: TestRun (0.01s)']) {
    assert.deepEqual(statuses([a, result(a,0,ok+'\n'+line)]), ['unknown']);
  }
});

test('a clipped later input cannot establish the absence of a matching rerun', () => {
  const a = request('a'), b = edit('b'), c = request('c');
  for (const earlier of [[a,result(a,1)], [a,result(a),b,result(b)], [b,result(b)]]) {
    const {items} = report([...earlier, {...c,clipped:true}, result(c)]);
    assert.equal(items.at(-1).status, 'unreadable_request');
    assert.equal(items.at(-1).links.at(-1).index, earlier.length);
  }
});

test('pytest requires an exact literal invocation and a consistent, final test summary', () => {
  for (const cmd of ['pytest','pytest tests/test_cart.py::TestCart::test_total -q',
    'python -m pytest -x -k total tests/','python3 -m pytest ./tests -vv']) {
    const a = request('a',cmd);
    a.content = JSON.stringify({cmd,workdir:'/project',yield_time_ms:1000,max_output_tokens:4096});
    for (const [state,text] of [
      ['passed','== 2 passed, 1 skipped, 3 warnings in 0.01s ==\n'],
      ['passed','.\n\x1b[32m1 passed\x1b[0m in 0.01s'],
      ['empty','no tests ran in 0.01s'], ['empty','2 skipped, 1 xfailed in 0.45s'],
      ['empty','1 deselected in 0.01s'], ['unknown','1 passed, 1 failed in 0.02s'], ['unknown','=== FAILURES ===\n1 passed in 0.02s'], ['unknown','test\rFAIL tests/x\n1 passed in 0.02s'],
      ['unknown','1 error in 0.01s\n2 passed in 0.01s'], ['unknown','FAILED tests/test.py\n1 passed in 0.02s'],
      ['unknown','1 passed in 0.01s\nmore output'], ['unknown','0 passed in 0.02s'],
      ['unknown','1 passed, 1 passed in 0.01s'], ['unknown','Tests: 1 passed, 1 total'], ['unknown',ok],
    ]) assert.deepEqual(statuses([a,result(a,0,text)]),[state],cmd+' '+text);
    assert.deepEqual(statuses([a,result(a,1,'1 passed in 0.01s')]),['no_retry']);
    assert.deepEqual(statuses([a,{...result(a,0,'2 passed in 0.01s'),clipped:true}]),['unknown']);
  }
  for (const cmd of ['pytest --collect-only','pytest -k --collect-only','pytest -k','python -c pytest','pytest && true',
    'pytest ../outside','py.test','pytest "$file"','pytest tests; echo ok','pytest -k one -k two']) {
    assert.equal(report([request('a',cmd)]).checks.length,0,cmd);
  }
});

test('pytest checks cannot refresh a different runner, path or filter', () => {
  const a = request('a','pytest -q'), b = request('b','pytest -k cart'), c = request('c'), d = request('d','pytest -q');
  const text = '1 passed in 0.02s';
  const rows = [a,result(a,1),b,result(b,0,text),c,result(c)];
  assert.deepEqual(statuses(rows),['no_retry','passed','passed']);
  assert.deepEqual(statuses([...rows,d,result(d,0,text)]),['retry_passed','passed','passed']);
  const claude = {...a, native_type:'assistant',tool:'Bash',content:'{"command":"pytest -q","description":"Run tests"}'};
  const ret = {...result(claude),native_type:'user',outcome:{status:'success',basis:'native_is_error'},content:text};
  const {checks} = report([claude,ret],{session:{...session,agent:'claude'}});
  assert.equal(checks[0].runner,'pytest');
  assert.equal(checkState(checks[0]),'passed');
});

test('Codex process headers require one matching exit and an explicit output boundary', () => {
  const a = request('test','pytest -q');
  const status = content => statuses([a,{...result(a),content}])[0];
  for (const header of ['Exit code: 0\nOutput:', 'Wall time: 1 second\nProcess exited with code 0\nFinal output:',
    'Chunk ID: 37ac\nWall time: 0.029 seconds\nProcess exited with code 0\nOriginal token count: 20\nOutput:']) {
    assert.equal(status(header+'\n2 passed in 0.10s'),'passed');
    assert.equal(status((header+'\n2 passed in 0.10s').replaceAll('\n','\r\n')),'passed');
  }
  for (const header of ['Exit code: 1\nOutput:', 'Process exited with code 0', 'Output:',
    'Exit code: 0\nExit code: 0\nOutput:', 'Exit code: 0\nProcess running with session ID 23\nOutput:',
    'Exit code: 0\nOutput:\nProcess exited with code 0\nFinal output:', 'Exit code: 0\nOutput:\nExit code: 1',
    'Exit code: 0\nOutput:\nWarning: truncated output', 'Script completed\nExit code: 0\nOutput:']) {
    assert.equal(status(header+'\n2 passed in 0.10s'),'unknown',header);
  }
  assert.equal(status('Exit code: 0\nOutput:\n2 passed in 0.10s\n…23 tokens truncated…'),'unknown');
  assert.equal(status('Exit code: 0\nOutput:\nTests: 2 passed, 2 total'),'unknown');
});
