import test from 'node:test';
import assert from 'node:assert/strict';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {analyzeTrace} from '../../internal/dashboard/web/trace-analysis.mjs';

test('the demo follows a recorded cross-provider edge, an error and a separately linked attempt', () => {
  const imported = parseOTLP(demoTrace, {includeContent: true});
  const {rows, timing, warnings} = analyzeTrace(imported.spans);
  assert.deepEqual([...imported.warnings, ...warnings], []);
  assert.equal(timing.elapsedMs, 4800);
  assert.equal(timing.toolTotal, 3);
  assert.equal(timing.overlapMs, 670);
  const [parent, , reviewer, error, , retry, , final] = rows;
  assert.equal(parent.provider, 'openai');
  assert.equal(reviewer.provider, 'anthropic');
  assert.equal(reviewer.parentKey, parent.key);
  assert.equal(error.parentKey, reviewer.key);
  assert.equal(error.status, 'error');
  assert.equal(error.tool, retry.tool);
  assert.deepEqual(retry.links, [error.key]);
  assert.equal(retry.status, 'ok');
  assert.match(final.answer, /10%.*20%/);
  assert.equal(final.parentKey, parent.key);
});

test('metadata mode preserves timing and hierarchy, including with reversed input', () => {
  const {spans} = parseOTLP(demoTrace);
  assert.equal(spans.length, 8);
  assert.doesNotMatch(JSON.stringify(spans), /Build investigator|discount|test\.log|read_artifact/);
  const {rows, timing} = analyzeTrace(spans);
  const reordered = analyzeTrace([...spans].reverse());
  assert.deepEqual(rows, reordered.rows);
  assert.deepEqual(timing, reordered.timing);
  assert.equal(rows[3].status, 'error');
  assert.equal(rows[3].parentKey, rows[2].key);
});
