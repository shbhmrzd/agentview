import assert from 'node:assert/strict';
import test from 'node:test';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';

function span(key, start, end, overrides = {}) {
  const [traceId, spanId] = key.split('/');
  const stamp = ms => ms === null ? null : String(1700000000000000001n + BigInt(ms) * 1000000n);
  return Object.freeze({
    key, traceId, spanId, start: stamp(start), end: stamp(end),
    operation: 'execute_tool', parentKey: null, links: [], ...overrides,
  });
}

function layout(result) {
  return result.rows.map(row => [row.key, row.relation, row.depth]);
}

test('parents precede children regardless of arrival order or clock skew', () => {
  const input = [
    span('a/d', null, null, {parentKey: 'a/p'}),
    span('a/b', 5, 7, {parentKey: 'a/p'}),
    span('a/c', 3, 4, {parentKey: 'a/p'}),
    span('a/a', 5, 9, {parentKey: 'a/p'}),
    span('a/p', 4, 11, {operation: 'invoke_agent'}),
  ];
  const result = analyzeTrace(input);
  assert.deepEqual(analyzeTrace([...input].reverse()), result);
  assert.deepEqual(layout(result), [
    ['a/p', 'root', 0], ['a/c', 'child', 1], ['a/a', 'child', 1],
    ['a/b', 'child', 1], ['a/d', 'child', 1],
  ]);
  assert.deepEqual(result.rows.map(row => row.startMs), [1, 0, 2, 2, null]);
  assert.match(result.warnings.join(' '), /before its parent/);
});

test('full trace identity scopes parentage and links stay separate', () => {
  const input = [
    span('a/2', 2, 3, {parentKey: 'a/1', links: ['b/1', 'c/1']}),
    span('b/1', 1, 5, {links: ['a/2']}),
    span('b/2', 2, 3, {parentKey: 'b/1'}),
  ];
  const result = analyzeTrace(input);
  assert.deepEqual(layout(result), [
    ['b/1', 'root', 0], ['b/2', 'child', 1], ['a/2', 'missing', 0],
  ]);
  assert.deepEqual(result.rows[2].links, ['b/1', 'c/1']);
  assert.match(result.warnings.join(' '), /parent is missing/);
  assert.match(result.warnings.join(' '), /linked span/);
});

test('malformed parent evidence cannot establish a root', () => {
  const result = analyzeTrace([span('x/1', 1, 3, {invalidParent: true})]);
  assert.deepEqual(layout(result), [['x/1', 'missing', 0]]);
});

test('an explicit link to a loaded trace leaves the two timelines separate', () => {
  const selected = span('a/1', 1, 5, {links:['b/1']});
  const keys = new Set(['a/1','b/1']);
  const {rows, timing, warnings} = analyzeTrace([selected],keys);
  assert.deepEqual(warnings,[]);
  assert.equal(rows.length,1);
  assert.equal(timing.elapsedMs,4);
  assert.match(analyzeTrace([selected]).warnings.join(' '),/linked span is missing/);
});

test('self and multi-span cycles stay visible without detaching descendants', () => {
  const result = analyzeTrace([
    span('x/d', 1, 8, {parentKey: 'x/c'}),
    span('x/a', 2, 5, {parentKey: 'x/a'}),
    span('x/b', 3, 6, {parentKey: 'x/c'}),
    span('x/c', 4, 7, {parentKey: 'x/b'}),
    span('x/e', 5, 6, {parentKey: 'x/d'}),
  ]);
  assert.deepEqual(layout(result), [
    ['x/a', 'cycle', 0], ['x/b', 'cycle', 0], ['x/c', 'cycle', 0],
    ['x/d', 'child', 1], ['x/e', 'child', 2],
  ]);
  assert.match(result.warnings.join(' '), /cycle/);
});

test('the observed window includes gaps and counts overlapping tool time once', () => {
  const result = analyzeTrace([
    span('x/a', 0, 100, {operation: 'invoke_agent'}),
    span('x/b', 1, 11), span('x/c', 3, 9), span('x/d', 4, 8),
    span('x/e', 11, 15), span('x/f', 14, 16), span('x/g', 20, 20),
  ]);
  assert.deepEqual(result.timing, {
    elapsedMs: 100, overlapMs: 7, timed: 7, total: 7, toolTimed: 6, toolTotal: 6,
  });
  assert.deepEqual(result.warnings, []);
});

test('clock precision preserves ties, touching intervals and nanosecond offsets', () => {
  const result = analyzeTrace([
    span('x/a', 0, 0, {start: '1700000000000000002', end: '1700000000000000004'}),
    span('x/b', 0, 0, {start: '1700000000000000001', end: '1700000000000000002'}),
  ]);
  assert.deepEqual(result.rows.map(row => [row.key, row.startMs, row.durationMs]), [
    ['x/b', 0, 0.000001], ['x/a', 0.000001, 0.000002],
  ]);
  assert.equal(result.timing.elapsedMs, 0.000003);
  assert.equal(result.timing.overlapMs, 0);
});

test('missing and reversed intervals cannot establish zero runtime or overlap', () => {
  const input = [span('x/1', 10, null), span('x/2', null, 12), span('x/3', 5, 3)];
  const result = analyzeTrace(input);
  assert.ok(result.rows.every(row => row.durationMs === null));
  assert.deepEqual(result.timing, {
    elapsedMs: null, overlapMs: null, timed: 0, total: 3, toolTimed: 0, toolTotal: 3,
  });
  assert.match(result.warnings.join(' '), /timestamps are missing/);
  assert.match(result.warnings.join(' '), /ends before it starts/);
  const partial = analyzeTrace([...input, span('x/4', 1, 6, {operation: 'chat'})]);
  assert.equal(partial.timing.elapsedMs, 9);
  assert.equal(partial.timing.overlapMs, null);
  assert.equal(partial.timing.timed, 1);
  assert.equal(analyzeTrace([]).timing.elapsedMs, null);
});

test('a deep parent chain does not depend on JavaScript call stack depth', () => {
  const n = 12000;
  const input = Array.from({length: n}, (_, i) =>
    span('x/' + i, n - i, n, {parentKey: i ? 'x/' + (i - 1) : null}));
  const result = analyzeTrace(input);
  assert.equal(result.rows.length, n);
  assert.equal(result.rows.at(-1).depth, n - 1);
});
