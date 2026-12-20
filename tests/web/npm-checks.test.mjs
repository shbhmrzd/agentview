import test from 'node:test';
import assert from 'node:assert/strict';
import {npmCommand, npmSummary} from '../../internal/dashboard/web/npm-checks.mjs';

const tap = '# tests 5\n# suites 1\n# pass 3\n# fail 0\n# cancelled 0\n# skipped 1\n# todo 1';
const jest = 'Test Suites: 1 passed, 1 total\nTests:       2 skipped, 3 passed, 5 total';
const vitest = ' Test Files  1 passed (1)\n      Tests  3 passed | 2 skipped (5)';
const blank = {ok:0, cached:0, noFiles:0, noTests:0, failed:0};
const positive = {lines:{...blank,ok:1},failureMarker:false};

test('npm commands preserve script and file scope without interpreting shell syntax', () => {
  for (const cmd of ['npm t','npm test','npm run test','npm test -- --runInBand --ci']) {
    assert.deepEqual(npmCommand(cmd),{runner:'npm',target:'test'},cmd);
  }
  assert.deepEqual(npmCommand('npm run test:unit -- --run ./tests/app.spec.ts'),
    {runner:'npm',target:'test:unit',run:'./tests/app.spec.ts'});
  for (const cmd of [
    'npm run','npm run lint','npm tests','npm install test','npm run test;true','npm test || true',
    'npm test | head','npm test -- --watch','npm test -- --listTests','npm test -- --dry-run',
    'npm test -- --passWithNoTests','npm test -- --updateSnapshot','npm test -- $(expr)',
    'npm test -- ../app','npm test -- /tmp/test.js','npm test -- a b','npm test -- tests/*',
    'npm test -- "literal"','npm test --','npm test\n','npm test  -- --run','npx jest',
  ]) assert.equal(npmCommand(cmd),undefined,cmd);
});

test('npm requires a consistent Node TAP/spec, Jest or Vitest summary', () => {
  for (const output of [
    'TAP version 13\nok 1 - cart\n1..1\n' + tap + '\n# duration_ms 43.43',
    tap.replaceAll('#','ℹ'), '> cart@1.0.0 test\n> jest\n\n' + jest + '\nSnapshots: 0 total',
    vitest.replaceAll('passed','\x1b[32mpassed\x1b[39m').replaceAll('\n','\r\n'),
  ]) assert.deepEqual(npmSummary(output),positive,output);
});

test('Playwright list output requires every announced test to pass', () => {
  const output = '> test:e2e\n> playwright test\n\nRunning 3 tests using 1 worker\n  3 passed (1.4m)';
  assert.deepEqual(npmCommand('npm run test:e2e'),{runner:'npm',target:'test:e2e'});
  assert.deepEqual(npmSummary(output),positive);
  assert.deepEqual(npmSummary('Running 1 test using 1 worker\n  1 passed (85ms)'),positive);
  for (const altered of ['3 passed (1.4m)',output.replace('3 passed','2 passed'),output+'\n2 passed (1s)']) {
    assert.deepEqual(npmSummary(altered).lines,blank,altered);
  }
  assert.equal(npmSummary(output+'\n1 flaky').failureMarker,true);
});

test('missing, duplicated and contradictory totals cannot support a pass', () => {
  for (const output of [
    'script completed','PASS test.js','1 passed','3 passed in 0.02s','Tests: 3 passed, 3 total',
    tap.split('\n').slice(0,-1).join('\n'), tap.replace('pass 3','pass 2'),
    tap.replace('# fail 0','ℹ fail 0'), tap + '\n' + tap, jest + '\n' + vitest,
    jest.replace('5 total','4 total'), jest.replace('1 passed','1 skipped'),
    vitest.replace('2 skipped','2 passed'),vitest.replace(' (5)',''),
  ]) assert.deepEqual(npmSummary(output).lines,blank,output);
});

test('empty, skipped, cached and failed runs stay distinct', () => {
  for (const output of [
    tap.replace('pass 3','pass 0').replace('skipped 1','skipped 4'),
    'Test Suites: 0 total\nTests: 0 total', vitest.replace('3 passed','3 todo'),
    'No tests found, exiting with code 0',
  ]) assert.deepEqual(npmSummary(output),{lines:{...blank,noTests:1},failureMarker:false},output);
  assert.equal(npmSummary('No test files found, exiting with code 0').lines.noFiles,1);
  assert.deepEqual(npmSummary('cache hit, replaying logs\n' + tap).lines,{...blank,cached:1});
  for (const output of [
    tap.replace('pass 3','pass 2').replace('fail 0','fail 1'),
    tap.replace('pass 3','pass 2').replace('cancelled 0','cancelled 1'),
    jest.replace('2 skipped','2 failed'),vitest.replace('1 passed','1 failed'),
  ]) assert.equal(npmSummary(output).failureMarker,true,output);
  assert.equal(npmSummary(jest.replace('2 skipped','2 failed')).lines.failed,1);
});

test('a contradictory marker anywhere blocks an otherwise valid summary', () => {
  for (const marker of [
    'FAIL src/cart.test.js','npm error code 1','npm ERR! code 1','  not ok 3 - app',
    '✖ failing tests:','Snapshots:   1 failed, 1 total','Errors  1 error',
    'No tests found','No test files found','Error: unhandled exception','Bail out!','progress\rFAIL src/test.js',
  ]) assert.equal(npmSummary(jest+'\n'+marker).failureMarker,true,marker);
});

test('Nx cache replays and errors outside individual tests cannot become fresh passes', () => {
  for (const marker of ['[local cache]','[remote cache]','Nx read the output from the cache']) {
    assert.deepEqual(npmSummary(marker+'\n'+jest).lines,{...blank,cached:1});
  }
  assert.ok(npmSummary(vitest+'\nVitest caught 1 unhandled error during the test run.').failureMarker);
  assert.ok(npmSummary('Running 3 tests using 1 worker\n3 passed (1s)\n1 error was not a part of any test').failureMarker);
});
