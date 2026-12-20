import test from 'node:test';
import assert from 'node:assert/strict';
import {jvmCommand, jvmSummary} from '../../internal/dashboard/web/jvm-checks.mjs';

const maven = text => jvmSummary(text, 'Maven');
const gradle = (text,target) => jvmSummary(text, 'Gradle', target);

test('Maven and Gradle retain the requested goal, task path and literal name filter', () => {
  for (const exe of ['mvn', 'mvnw', './mvnw']) {
    assert.deepEqual(jvmCommand(exe + ' -B clean test -Dtest=shop.CartTest#adds'),
      {runner:'Maven', target:'test', run:'shop.CartTest#adds'});
    assert.equal(jvmCommand(exe + ' -q -Dtest=CartTest verify').target,'verify');
  }
  for (const exe of ['gradle', 'gradlew', './gradlew']) {
    assert.deepEqual(jvmCommand(exe + ' --no-daemon clean :shop:app-core:test --tests shop.CartTest.adds --console=plain'),
      {runner:'Gradle', target:':shop:app-core:test', run:'shop.CartTest.adds'});
    assert.equal(jvmCommand(exe + ' test --tests=CartTest --rerun-tasks').run,'CartTest');
  }
});

test('exclude alternate tasks, skip options, shell syntax and ambiguous selections', () => {
  for (const cmd of ['gradle', 'mvn clean', 'mvn test-compile', 'mvn compile', 'mvn test -DskipTests',
    'mvn test -Dmaven.test.skip=true', 'mvn verify -Dmaven.test.failure.ignore=true', 'mvn test -Dtest=*',
    'mvn test -Dtest=A -Dtest=B', 'mvn -Dtest=A# test', 'mvn test; true', 'mvn test | tee log',
    'cd app && ./gradlew test', 'gradle test --tests', 'gradle :a::test', 'gradle testcase',
    'gradle test --tests *', 'gradle test --tests=A --tests=B', './gradlew test --tests $(which java)',
    'gradle test -x test', 'gradle test --dry-run', './gradlew test clean', 'gradlew test build',
    'gradle test > out', 'gradle test\nmvn test']) assert.equal(jvmCommand(cmd),undefined,cmd);
});

const result = '[INFO] Tests run: 4, Failures: 0, Errors: 0, Skipped: 1';
test('Surefire aggregate shows execution, independent of class timing and build banners', () => {
  const output = ['[INFO] Running shop.CartTest', result + ', Time elapsed: 0.012 s -- in shop.CartTest',
    '[INFO] Results:', result.replace('INFO','\x1b[33mWARNING\x1b[0m'), '[INFO] BUILD SUCCESS'].join('\r\n');
  assert.deepEqual(maven(output), {lines:{ok:1,cached:0,noFiles:0,noTests:0,failed:0},failureMarker:false});
  assert.equal(maven('Tests run: 1, Failures: 0, Errors: 0, Skipped: 0').lines.ok,1);
  for (const text of ['[INFO] BUILD SUCCESS','[INFO] Running shop.CartTest','someone said ' + result,
    result + ', Time elapsed: 0.012 s -- in shop.CartTest']) assert.equal(maven(text).lines.ok,0);
  for (const text of ['[INFO] Tests are skipped.', '[INFO] No tests to run.',
    result.replace('run: 4','run: 1'), 'Tests run: 0, Failures: 0, Errors: 0, Skipped: 0']) {
    assert.equal(maven(text).lines.noTests,1,text);
    assert.equal(maven(text).lines.ok,0);
  }
});

test('Maven conflicting failure, flaky and impossible counts prevent positive interpretation', () => {
  for (const text of ['[INFO] BUILD FAILURE', '[ERROR] Failed to execute goal', 'There are test failures.',
    result.replace('Failures: 0','Failures: 1'), result.replace('Errors: 0','Errors: 1'),
    result.replace('Skipped: 1','Skipped: 12'), result + ', Flakes: 1', result + ', Time elapsed: 1 s <<< FAILURE!']) {
    assert.equal(maven(result + '\n' + text).failureMarker,true,text);
  }
});

test('Gradle requires a test outcome under the selected task even on a successful build', () => {
  const task = '> Task :app:test\n', pass = 'shop.CartTest > addsItem() PASSED\n', build = 'BUILD SUCCESSFUL in 1s';
  assert.equal(gradle(task + pass + build,':app:test').lines.ok,1);
  assert.equal(gradle(task + '2 tests completed, 0 failed, 1 skipped\n' + build,'app:test').lines.ok,1);
  assert.equal(gradle('> Task :test\n1 test completed\n' + build).lines.ok,1);
  for (const text of [build,task + build, pass, '> Task :app:testClasses\n' + pass,
    '> Task :app:test UP-TO-DATE\n' + pass, task + '> Task :compileJava\n' + pass]) {
    assert.equal(gradle(text).lines.ok,0,text);
  }
  assert.equal(gradle(task + pass,':test').lines.ok,0);
  const scoped = gradle('> Task :api:test FROM-CACHE\n' + task + pass,':api:test');
  assert.equal(scoped.lines.cached,1);
  assert.equal(scoped.lines.ok,0);
});

test('Gradle distinguishes no source, skipped tests and reused task output', () => {
  const task = '> Task :test';
  const output = ['> Task :compileJava UP-TO-DATE', task + ' UP-TO-DATE', '> Task :app:test FROM-CACHE',
    '> Task :lib:test NO-SOURCE', '> Task :billing:test SKIPPED', 'BUILD SUCCESSFUL in 124ms'].join('\n');
  assert.deepEqual(gradle(output),{lines:{ok:0,cached:2,noFiles:1,noTests:1,failed:0},failureMarker:false});
  for (const text of ['1 test completed, 1 skipped','0 tests completed','CartTest > addsItem() SKIPPED']) {
    assert.equal(gradle(task + '\n' + text).lines.noTests,1,text);
  }
});

test('Gradle suppresses passes on failing tests, failed tasks and ambiguous summaries', () => {
  for (const text of ['1 test completed, 1 failed', '3 tests completed, 1 failed, 1 skipped',
    '1 test completed, 2 skipped','0 tests completed','1 test completed, 1 skipped',
    '1 test completed\n1 test completed','> Task :test FROM-CACHE','2 tests completed, 1 error', 'CartTest > removesItem() FAILED',
    '> Task :test FAILED', 'BUILD FAILED in 345ms','FAILURE: Build failed with an exception.',
    'There were failing tests. See the report at: /build']) {
    assert.equal(gradle('> Task :test\nCartTest > addsItem() PASSED\n' + text).failureMarker,true,text);
  }
  assert.equal(gradle(result).lines.ok,0);
  assert.equal(maven('> Task :test\n1 test completed\n').lines.ok,0);
});
