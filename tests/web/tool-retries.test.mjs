import test from 'node:test';
import assert from 'node:assert/strict';
import {toolRetries} from '../../internal/dashboard/web/tool-retries.mjs';

function attempt(id, status, content = '{"cmd":"npm test"}') {
  const call = {id, kind:'tool.requested', tool:'exec_command', call_id:id, captured:true, content, correlation_status:'pending'};
  const result = {id:id+'-result', kind:'tool.result', tool:call.tool, call_id:id, request:{id, call_id:id},
    correlation_status:'paired', outcome:{status}};
  return [call,result];
}
const fail = attempt('a','failure'), pass = attempt('b','success');
function scan(entries, {checks=[],gaps=[]} = {}) {
  const events = entries.map((e,i) => ({source:{path:'/demo', kind:'jsonl', reader_id:'r', generation:1, offset:i+1},...e}));
  return toolRetries({events}, {checks,gaps}, {includeContent:true});
}

test('tool recoveries stay separate from supported checks and require literal input and paired results', () => {
  const rows = [...fail,...pass];
  const [item] = scan(rows);
  assert.equal(item.status,'tool_succeeded');
  assert.equal(item.tone,'neutral');
  assert.deepEqual(item.links.map(link => link.index),[0,1,2,3]);
  assert.deepEqual(scan(rows, {checks:[{request:0}]}), []);
  assert.equal(scan([...fail,...attempt('b','success','{"cmd":"npm test -- other"}')])[0].status,'tool_no_retry');
  assert.deepEqual(scan([...fail,...attempt('b','failure')]).map(item=>item.status), ['tool_failed','tool_no_retry']);
});

test('exact repeated inputs in conflicting directories retain evidence without inferring recovery', () => {
  const at = (rows,context_cwd) => rows.map(e => ({...e,context_cwd}));
  const first = at(fail,'/private-a');
  assert.equal(scan([...first,...at(pass,'/private-a')])[0].status,'tool_succeeded');
  for (const next of [at(pass,'/private-b'),pass,[...at([pass[0]],'/private-a'),{...pass[1],context_cwd:'/private-b'}]]) {
    const [item] = scan([...first,...next]);
    assert.equal(item.status,'uncertain');
    assert.deepEqual(item.links.map(link => link.index),[0,1,2,3]);
    assert.doesNotMatch(JSON.stringify(item),/private-/);
  }
});

test('overlap, missing links, clipped requests, partial history and duplicate results cannot establish a retry outcome', () => {
  for (const rows of [
    [fail[0],pass[0],fail[1],pass[1]], [...fail,pass[0]], [...fail,{...pass[0],clipped:true},pass[1]],
    [...fail,...pass,{...pass[1],id:'duplicate'}], [...fail,pass[0],{...pass[1],tool:'other'}],
  ]) assert.equal(scan(rows)[0].status,'uncertain');
  assert.deepEqual(scan([...fail,...pass],{gaps:['partial history']}),[]);
  assert.deepEqual(toolRetries({events:[{get content(){throw Error('read');}}]}, {gaps:[],checks:[]}),[]);
});
