import {test} from 'node:test';
import assert from 'node:assert/strict';
import {checkAnswer} from '../../internal/dashboard/web/trace-checks.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';

const finding = 'The fixture passes 10% but the assertion expects 20%.';

test('changing only the final response changes the assessment while tool outcomes stay fixed', () => {
  const doc = JSON.parse(demoTrace);
  const spans = doc.resourceSpans[0].scopeSpans[0].spans;
  const final = spans.at(-1);
  const response = final.attributes.find(a => a.key === 'gen_ai.output.messages').value;
  const original = parseOTLP(demoTrace, {includeContent:true}).spans;
  const result = input => checkAnswer(input.at(-1), finding, 'contains').verdict;
  const tools = rows => rows.filter(s => s.operation === 'execute_tool');
  assert.equal(result(original), 'supported');
  assert.equal(result(parseOTLP(demoTrace).spans), 'insufficient');

  const variant = (content, finish_reason) => {
    response.stringValue = JSON.stringify([{role:'assistant', parts:[{type:'text', content}], finish_reason}]);
    const rows = parseOTLP(JSON.stringify(doc), {includeContent:true}).spans;
    assert.deepEqual(tools(rows), tools(original));
    return result(rows);
  };
  assert.equal(variant('The test passed. No investigation was needed.', 'stop'), 'contradicted');
  assert.equal(variant(finding, 'length'), 'insufficient');
  assert.equal(variant(finding + 'x'.repeat(8192), 'stop'), 'insufficient');
});

const span = {answer: 'The discount is 10%.', status: 'ok'};

test('a wrong answer contradicts the expectation even with identical successful tool evidence', () => {
  const response = {...span, tool: 'test', output: 'All tests passed'};
  assert.equal(checkAnswer(response, span.answer).verdict, 'supported');
  const wrong = {...response, answer: 'The discount is 20%.'};
  assert.equal(checkAnswer(wrong, span.answer).verdict, 'contradicted');
});

test('missing, incomplete or withheld answers cannot be graded from a preview or tool output', () => {
  for (const answer of [null, undefined, '', '  ', ['answer']]) {
    const record = {answer, operation: 'execute_tool', output: 'answer', status: 'ok'};
    assert.equal(checkAnswer(record, 'answer', 'contains').verdict, 'insufficient');
  }
});

test('blank expectations and unknown rules are never passes', () => {
  for (const value of ['', null, undefined, ' ', '\r\n', 10]) {
    assert.equal(checkAnswer(span, value, 'contains').verdict, 'insufficient');
  }
  assert.equal(checkAnswer(span, span.answer, 'regex').verdict, 'insufficient');
});

test('literal contains is opt-in and respects case', () => {
  assert.equal(checkAnswer(span, '10%').verdict, 'contradicted');
  assert.equal(checkAnswer(span, '10%', 'contains').verdict, 'supported');
  assert.equal(checkAnswer(span, 'Discount', 'contains').verdict, 'contradicted');
  assert.equal(checkAnswer(span, '.*', 'contains').verdict, 'contradicted');
  assert.equal(checkAnswer({answer: '<em>10%</em>'}, '10%', 'exact').verdict, 'contradicted');
});

test('line ending normalization preserves leading and trailing whitespace', () => {
  const multiline = {answer: ' A\r\nB\rC '};
  assert.equal(checkAnswer(multiline, ' A\nB\nC ').verdict, 'supported');
  assert.equal(checkAnswer(multiline, 'A\nB\nC').verdict, 'contradicted');
  assert.equal(checkAnswer(multiline, 'B\r\nC', 'contains').verdict, 'supported');
});

test('the verdict does not echo the expected or recorded text', () => {
  for (const expected of ['secret', 'another secret']) {
    const result = checkAnswer({answer: 'secret'}, expected);
    assert.doesNotMatch(JSON.stringify(result), /secret/);
  }
});
