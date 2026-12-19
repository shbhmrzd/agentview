import test from 'node:test';
import assert from 'node:assert/strict';
import {recordedChecks} from '../../internal/dashboard/web/check-evidence.mjs';

const session = {agent:'codex', session_id:'build', path:'/log', capture_mode:'file_observation', status:'watching'};
const command = (id, cmd = 'go test ./...', workdir = '/example') => ({
  id, kind:'tool.requested', call_id:id, tool:'exec_command', native_type:'response_item:function_call',
  captured:true, content:JSON.stringify({cmd,workdir}), correlation_status:'pending',
});
const edit = id => ({...command(id),tool:'apply_patch',native_type:'response_item:custom_tool_call',
  content:'*** Begin Patch\n*** Update File: sensitive.go\n*** End Patch'});
function result(request, output = 'ok  example/pkg  0.04s', exit_code = 0) {
  const {tool,id} = request;
  return {id:id+'-result', tool, kind:'tool.result', call_id:id, request:{id,call_id:id}, correlation_status:'paired',
    native_type:request.native_type+'_output', captured:true, content:JSON.stringify({exit_code,output}),
    error:exit_code !== 0, outcome:{basis:'recorded_process_exit; not overall task outcome',
      status:exit_code ? 'failure' : 'success', exit_code}};
}
function read(rows, overrides = {}) {
  const events = rows.map((row,i) => ({source:{kind:'jsonl',reader_id:'read',path:'/log',generation:1,offset:i*10},...row}));
  return {events,session,...overrides};
}
const analyze = input => recordedChecks(input,{includeContent:true});

test('keeps earlier checks, a later edit and repeat distinct from narrower checks and other worktrees', () => {
  const first = command('a'), change = edit('b'), narrow = command('c','go test -run TestRetry ./pkg'),
    other = command('d','go test ./...','/other'), again = command('e');
  const {checks} = analyze(read([first,result(first),change,result(change),narrow,result(narrow),
    other,result(other),again,result(again,'FAIL\texample/pkg\t0.005s',1)]));
  assert.deepEqual(checks.map(c => c.attempt),[1,1,1,2]);
  assert.equal(checks[0].after.request,2);
  assert.equal(checks[0].after.result,3);
  assert.equal(checks[0].repeat,8);
  assert.equal(checks[1].run,'TestRetry');
  assert.equal(checks[1].target,'./pkg');
  assert.equal(checks[2].directory,'/other');
  assert.equal(checks[3].before.request,2);
  assert.equal(checks[3].after,undefined);
  assert.deepEqual(checks[3].outcome,{status:'failure',basis:'Process exit 1'});
  assert.equal(checks[3].lines.failed,1);
});

test('package lines stay independent of native outcome, even on exit zero', () => {
  const a = command('a');
  const output = 'ok  p  0.016s\n?  q  [no test files]\r\nok  r  (cached)\nok  s  0.001s [no tests to run]\n' +
    'someone said ok t 0.3s\nFAIL  u  0.02s';
  const check = analyze(read([a,result(a,output)])).checks[0];
  assert.deepEqual(check.lines,{ok:1,cached:1,noFiles:1,noTests:1,failed:1});
  assert.equal(check.outcome.basis,'Process exit 0');
  assert.equal(check.passed,undefined);
  assert.equal(analyze(read([a,{...result(a,output),clipped:true}])).checks[0].lines,null);
  const weak = analyze(read([a,{...result(a),outcome:{status:'success',basis:'unknown'}}])).checks[0];
  assert.equal(weak.outcome,undefined);
  assert.equal(weak.lines,null);
});

test('Claude status is a tool flag, and the request supplies no working directory', () => {
  const a = {...command('a'),tool:'Bash',native_type:'assistant',content:'{ "command": "go test" }'};
  const returned = {...result(a),native_type:'user',content:'? \texample/pkg\t[no test files]',
    outcome:{status:'success',basis:'native_is_error'}};
  const check = analyze(read([a,returned],{session:{...session,agent:'claude'}})).checks[0];
  assert.equal(check.outcome.basis,'Native is_error=false');
  assert.equal(check.directory,null);
  assert.equal(check.lines.noFiles,1);
});

test('literal requests only, no shell syntax, duplicate keys, unsupported flags or content inference', () => {
  const invalid = ['go test ./...; true','go test ./... | tee log','cd pkg && go test','go test ./...\n',
    'go test -run','go test -run Test.* ./...','go test -list Test ./...','go test ./../pkg',
    'go test ./pkg ./other','go test ./... -args echo','go test $(echo ./...)','go test -c','go test "pkg"'];
  for (const cmd of invalid) assert.equal(analyze(read([command('a',cmd)])).checks.length,0,cmd);
  for (const patch of [
    {content:'{"cmd":"other","cmd":"go test"}'}, {content:'{"cmd":"go test","shell":"other"}'},
    {content:'{"cmd":"go test","workdir":""}'}, {content:'go test'}, {captured:false}, {clipped:true},
    {partial_record:true}, {tool:'exec'}, {native_type:'message'}, {inherited:true},
  ]) assert.equal(analyze(read([{...command('a'),...patch}])).checks.length,0);
  assert.equal(analyze(read([command('a','go test ./internal/pkg/...')])).checks[0].target,'./internal/pkg/...');
});

test('no pairing on duplicate IDs, absent results, unsupported tool links or partial records', () => {
  const a = command('a'), b = edit('b'), r = result(a);
  for (const rows of [[a,b,result(b)], [a,r,{...r,id:'again'}], [a,{...r,tool:'other'}],
    [a,{...r,request:{id:'b',call_id:'a'}}], [a,{...r,partial_record:true}]]) {
    const check = analyze(read(rows)).checks[0];
    assert.equal(check.result,null);
    assert.equal(check.ordered,undefined);
    assert.equal(check.after,undefined);
  }
});

test('a tool returning a running session cannot put a later edit after the check', () => {
  const a = command('a'), b = edit('b');
  const running = {...result(a),content:'{"session_id":1234}',outcome:{status:'unknown'}};
  const check = analyze(read([a,running,b,result(b)])).checks[0];
  assert.equal(check.result,1);
  assert.equal(check.outcome,undefined);
  assert.equal(check.ordered,undefined);
  assert.equal(check.after,undefined);
});

test('overlapping or unfinished edits suppress order even when clocks or other returns suggest it', () => {
  const a = command('a'), b = edit('b'), c = edit('c');
  for (const rows of [[a,b,result(b),result(a)], [b,a,result(a),result(b)], [b,c,result(c),a,result(a)]]) {
    const check = analyze(read(rows)).checks[0];
    assert.notEqual(check.overlap,undefined);
    assert.equal(check.ordered,undefined);
  }
  const same = read([a,result(a),b,result(b)]);
  same.events[2].source.offset = same.events[1].source.offset;
  assert.equal(analyze(same).checks[0].overlap.request,2);
});

test('missing session identity and partial histories withhold ordering, different source reads never combine', () => {
  const a = command('a'), b = edit('b'), rows = [a,result(a),b,result(b)];
  for (const overrides of [{partial:true},{session:{...session,session_id:''}}]) {
    const report = analyze(read(rows,overrides));
    assert.ok(report.gaps.length);
    assert.equal(report.checks[0].after,undefined);
  }
  for (const patch of [{reader_id:'other'},{generation:2},{path:'/other'},{offset:-1}]) {
    const input = read(rows);
    Object.assign(input.events[2].source,patch);
    assert.equal(analyze(input).checks.length,0);
  }
  const left = analyze(read(rows.slice(0,2)));
  const right = analyze(read(rows.slice(2),{session:{...session,session_id:'other'}}));
  assert.equal(left.checks[0].after,undefined);
  assert.equal(right.checks.length,0);
  assert.equal(right.edits.length,1);
});

test('metadata only never reads requests or exposes contents', () => {
  const input = read([command('a'),edit('b')]);
  for (const e of input.events) Object.defineProperty(e,'content',{get() { throw Error('content read'); }});
  const report = recordedChecks(input);
  assert.match(report.gaps[0],/include-content/);
  assert.deepEqual(report.checks,[]);
  assert.deepEqual(report.edits,[]);
});
