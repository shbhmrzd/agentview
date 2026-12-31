import test from 'node:test';
import assert from 'node:assert/strict';
import {fileEdits} from '../../internal/dashboard/web/file-edits.mjs';

const patch = body => `*** Begin Patch\n${body}\n*** End Patch\n`;
const options = {includeContent:true};
function history(contents, agent = 'codex') {
  const session = {agent, path:'/log', status:'watching', session_id:'s', capture_mode:'file_observation'};
  const events = contents.map((content,i) => ({
    id:`e${i}`, kind:'tool.requested', call_id:`c${i}`, captured:true, content, correlation_status:'pending',
    tool:agent === 'codex' ? 'apply_patch' : 'Edit',
    native_type:agent === 'codex' ? 'response_item:custom_tool_call' : 'assistant',
    source:{path:'/log', kind:'jsonl', generation:1, reader_id:'r', offset:i*10}
  }));
  return {session, events};
}

test('multi-file patch keeps hunk context and move target; repeated paths retain source order', () => {
  const h = history([patch('*** Update File: a b\n@@ fn\n context\n-old\n+new\n*** Delete File: c'),
    patch('*** Update File: a b\n*** Move to: renamed'), patch('*** Add File: __proto__\n+ok')]);
  const {files} = fileEdits(h,options);
  assert.deepEqual(files.map(f => f.path), ['a b','c','__proto__']);
  assert.deepEqual(files[0].changes.map(c => c.request), [0,1]);
  assert.deepEqual(files[0].changes[0].lines, ['@@ fn',' context','-old','+new']);
  assert.equal(files[0].changes[1].target, 'renamed');
  assert.equal(files[1].changes[0].action, 'Delete');
  assert.equal(files[2].changes[0].status, 'unknown');
});

test('function-call envelopes work, but conflicting, incomplete or clipped edits are not reconstructed', () => {
  const input = patch('*** Add File: real\n+hello');
  const h = history([JSON.stringify({input}), JSON.stringify({input,patch:input}),
    input.slice(0,-10), patch('*** Update File: a\n@@\n+good\n*** Unknown: b'), input, input, input]);
  h.events[0].native_type = h.events[1].native_type = 'response_item:function_call';
  h.events[4].clipped = h.events[5].partial_record = h.events[6].inherited = true;
  const result = fileEdits(h, options);
  assert.equal(result.skipped, 6);
  assert.deepEqual(result.files.map(f => f.path), ['real']);
  assert.equal(result.files[0].changes.length, 1);
});

test('Claude Edit preserves snippets, rejects duplicate path keys and never treats a Write as a diff', () => {
  const h = history([JSON.stringify({file_path:'a',old_string:'one\ntwo\n',new_string:'three\n'}),
    '{"file_path":"a","file_path":"b","old_string":"a","new_string":"b"}',
    JSON.stringify({file_path:'a',content:'-literal\n+text'})], 'claude');
  h.events[2].tool = 'Write';
  const {files,skipped} = fileEdits(h,options);
  assert.equal(skipped, 1);
  assert.equal(files.length, 1);
  assert.deepEqual(files[0].changes[0].lines, ['-one','-two','+three']);
  assert.deepEqual(files[0].changes[1].lines, ['-literal','+text']);
  assert.equal(files[0].changes[1].action,'Write');
});

test('no consent, mismatched reader, shell text and reused calls cannot manufacture evidence', () => {
  const input = patch('*** Delete File: hidden');
  const h = history([input,input,input]);
  assert.deepEqual(fileEdits(h).files, []);
  h.events[1].source.reader_id = 'another';
  assert.deepEqual(fileEdits(h,options).files, []);
  h.events[1].source.reader_id = 'r';
  h.events[1].tool = 'exec_command';
  h.events[2].call_id = 'c0';
  const result = {...h.events[0], id:'result', kind:'tool.result', native_type:'response_item:custom_tool_call_output',
    correlation_status:'paired', request:{id:'e0',call_id:'c0'}, source:{...h.events[0].source,offset:40},
    outcome:{basis:'recorded_process_exit; not overall task outcome',exit_code:0,status:'success'}};
  h.events.push(result);
  assert.deepEqual(fileEdits(h,options).files[0].changes.map(c => c.status), ['unknown','unknown']);
  h.events[2].call_id = 'c2';
  assert.deepEqual(fileEdits(h,options).files[0].changes.map(c => c.status), ['success','unknown']);
});

test('partial reads and record limits are explicit, with no half-parsed multi-file patch', () => {
  const h = history([...Array(499).fill(patch('*** Delete File: a')),patch('*** Delete File: b\n*** Delete File: c')]);
  h.partial = true;
  const report = fileEdits(h,options);
  assert.equal(report.partial, true);
  assert.equal(report.limited, true);
  assert.equal(report.files.length,1);
  assert.equal(report.files[0].changes.length,499);
});
