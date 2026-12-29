import test from 'node:test';
import assert from 'node:assert/strict';
import {
  extractEditedFiles,
  parseApplyPatch,
  formatToolRequest,
  formatToolResult,
  resumeCommand,
} from '../../internal/dashboard/web/files.mjs';

test('extractEditedFiles groups Claude and Codex edits with paired results', () => {
  const events = [
    {
      kind: 'tool.requested',
      tool: 'Edit',
      call_id: 'e1',
      captured: true,
      working_directory: '/repo',
      content: JSON.stringify({file_path: '/repo/src/app.ts', old_string: 'const a = 1;', new_string: 'const a = 2;'}),
    },
    {
      kind: 'tool.result',
      tool: 'Edit',
      call_id: 'e1',
      captured: true,
      error: false,
      outcome: {status: 'success'},
      content: 'Updated /repo/src/app.ts',
    },
    {
      kind: 'tool.requested',
      tool: 'apply_patch',
      call_id: 'p1',
      captured: true,
      working_directory: '/repo',
      content: JSON.stringify({
        input: '*** Begin Patch\n*** Update File: src/app.ts\n@@\n-const a = 2;\n+const a = 3;\n*** Add File: src/new.ts\n+export const ok = true;\n*** End Patch\n',
      }),
    },
    {
      kind: 'tool.result',
      tool: 'apply_patch',
      call_id: 'p1',
      captured: true,
      error: true,
      outcome: {status: 'failure'},
      content: 'Patch failed',
    },
    {
      kind: 'tool.requested',
      tool: 'Write',
      call_id: 'w1',
      captured: true,
      working_directory: '/repo',
      content: JSON.stringify({file_path: 'README.md', content: '# Hi\nLine 2'}),
    },
  ];

  const {files, totalEdits} = extractEditedFiles(events, '/repo');
  assert.equal(totalEdits, 4);
  assert.equal(files.length, 3);

  const readme = files.find(f => f.displayPath === 'README.md');
  assert.equal(readme.lastOp, 'written');
  assert.equal(readme.unknown, 1);
  assert.deepEqual(readme.edits[0].lines, ['+# Hi', '+Line 2']);

  const app = files.find(f => f.displayPath === 'src/app.ts');
  assert.equal(app.edits.length, 2);
  assert.equal(app.succeeded, 1);
  assert.equal(app.failed, 1);
  assert.deepEqual(app.edits[0].lines, ['-const a = 1;', '+const a = 2;']);

  const added = files.find(f => f.displayPath === 'src/new.ts');
  assert.equal(added.lastOp, 'added');
  assert.equal(added.failed, 1);
});

test('parseApplyPatch handles moves and deletes', () => {
  const patch = '*** Begin Patch\n*** Update File: a.go\n*** Move to: pkg/b.go\n@@\n-old\n+new\n*** Delete File: dead.go\n*** End Patch';
  const items = parseApplyPatch(patch, '/w');
  assert.equal(items.length, 2);
  assert.equal(items[0].path, '/w/pkg/b.go');
  assert.equal(items[0].movedFrom, 'a.go');
  assert.equal(items[1].op, 'deleted');
  assert.equal(items[1].displayPath, 'dead.go');
});

test('formatToolRequest and formatToolResult unwrap shell commands and multi-line output', () => {
  const req = formatToolRequest({
    kind: 'tool.requested',
    tool: 'exec_command',
    captured: true,
    content: JSON.stringify({cmd: 'pytest -q\n  tests/test_auth.py', workdir: '/repo'}),
  });
  assert.equal(req.kind, 'shell');
  assert.equal(req.summaryHint, 'pytest -q tests/test_auth.py');
  assert.equal(req.workdir, '/repo');

  const res = formatToolResult({
    kind: 'tool.result',
    tool: 'exec_command',
    captured: true,
    outcome: {exit_code: 1},
    content: JSON.stringify({exit_code: 1, output: 'line 1\nFAILED tests/test_auth.py::test_login\nline 3', wall_time_seconds: 0.4}),
  });
  assert.equal(res.exitCode, 1);
  assert.equal(res.wallSeconds, 0.4);
  assert.equal(res.hasFailureLine, true);
  assert.equal(res.isStructuredJSON, true);
  assert.equal(res.output, 'line 1\nFAILED tests/test_auth.py::test_login\nline 3');
});

test('resumeCommand formats copy-ready Claude and Codex commands safely', () => {
  assert.equal(
    resumeCommand({agent: 'claude', session_id: 'abc-123', directory: '/Users/dev/my app'}),
    "cd '/Users/dev/my app' && claude --resume abc-123"
  );
  assert.equal(
    resumeCommand({agent: 'codex', session_id: 'xyz_99', directory: '/repo'}),
    'cd /repo && codex resume xyz_99'
  );
  assert.equal(resumeCommand({agent: 'rovo', session_id: 'r1', directory: '/repo'}), '');
  assert.equal(resumeCommand({agent: 'claude'}), '');
});
