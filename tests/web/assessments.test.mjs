import assert from 'node:assert/strict';
import test from 'node:test';
import {createNotebook} from '../../internal/dashboard/web/assessments.mjs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';
import {serializeBranch} from '../../internal/dashboard/web/trace-bundle.mjs';

const evidence = 'The fixture passes 10% but the assertion expects 20%.';
const rule = {task:'discount', criterion:'Names both rates', rubric:'v1', version:'A', judge:'contains', expected:evidence};
const original = () => parseOTLP(demoTrace, {includeContent:true}).spans;
function variant(edit) {
  const doc = JSON.parse(demoTrace);
  edit(doc.resourceSpans[0].scopeSpans[0].spans.at(-1));
  return parseOTLP(JSON.stringify(doc), {includeContent:true}).spans;
}

test('a model answer can pass despite a failed tool, but identical tools cannot rescue the wrong answer', () => {
  const demo = original();
  const wrong = variant(span => {
    const output = span.attributes.find(a => a.key === 'gen_ai.output.messages').value;
    const messages = JSON.parse(output.stringValue);
    messages[0].parts[0].content = 'Everything passed.';
    output.stringValue = JSON.stringify(messages);
  });
  assert.deepEqual(wrong.slice(0,-1), demo.slice(0,-1));
  assert.equal(demo[3].status, 'error');
  for (const [spans, expected] of [[demo,'supported'], [wrong,'contradicted']]) {
    const book = createNotebook(spans);
    const key = spans.at(-1).key;
    book.save(key, {...rule, verdict:'supported'});
    assert.equal(book.get(key).verdict, expected);
    assert.throws(() => book.save(spans[3].key, rule), /model call/);
  }
});

test('a missing inbound prompt, hidden content or an incomplete pair blocks both judges', () => {
  const missing = variant(span => {
    span.attributes = span.attributes.filter(a => a.key !== 'gen_ai.input.messages');
  }).at(-1);
  assert.ok(missing.answer.includes(evidence));
  const complete = original().at(-1);
  for (const span of [missing, parseOTLP(demoTrace).spans.at(-1), {...complete,answer:null},
    {...complete,inputClipped:true}, {...complete,outputClipped:true}, {...complete,prompt:undefined,input:'preview'}]) {
    const book = createNotebook([span]);
    for (const judge of ['contains','human']) {
      book.save(span.key, {...rule,judge,verdict:'supported'});
      assert.equal(book.get(span.key).verdict, 'insufficient');
      assert.deepEqual(book.report().total, {eligible:1, graded:0, supported:0});
    }
  }
});

test('the denominator includes pending and insufficient calls and separates human and text checks', () => {
  const spans = original();
  const book = createNotebook(spans);
  const plan = spans[1].key, diagnosis = spans[6].key, final = spans[7].key;
  assert.equal(book.report().pending, 3);
  book.save(final, rule);
  book.save(diagnosis, {...rule, task:'review', judge:'human', expected:undefined, verdict:'insufficient'});
  assert.equal(book.report().pending, 1);
  assert.deepEqual(book.report().total, {eligible:3, graded:1, supported:1});
  book.save(diagnosis, {...rule, task:'review', judge:'human', expected:undefined, verdict:'contradicted'});
  assert.throws(() => book.save(plan, {judge:'exclude', reason:' '}), /reason/);
  book.save(plan, {judge:'exclude', reason:'Planning only'});
  const {total, excluded, pending, checks, human} = book.report();
  assert.deepEqual(total, {eligible:2, graded:2, supported:1});
  assert.deepEqual([excluded, pending], [1,0]);
  assert.deepEqual(human, {eligible:1, graded:1, supported:0});
  assert.deepEqual(checks, {eligible:1, graded:1, supported:1});
  book.remove(plan);
  assert.equal(book.report().total.eligible, 3);
  assert.equal(book.report().pending, 1);
});

test('A/B comparisons require unique assignments, matching judgments and two graded versions', () => {
  const a = original().at(-1);
  const b = {...a, traceId:'2'.repeat(32), answer:'No discrepancy.', prompt:'Another prompt'};
  b.key = b.traceId + '/' + b.spanId;
  const other = original()[1], candidate = {...rule, version:'B'};
  const book = createNotebook([b, a, other]);
  const outcome = () => book.report().pairs[0].outcome;
  book.save(b.key, candidate);
  assert.equal(outcome(), 'Unpaired');
  book.save(a.key, rule);
  assert.equal(outcome(), 'Regression');
  book.save(a.key, candidate);
  assert.equal(outcome(), 'Ambiguous versions');
  book.save(b.key, rule);
  assert.equal(outcome(), 'Improvement');
  book.save(a.key, rule);
  for (const change of [{rubric:'v2'}, {expected:'another'}, {criterion:'another'}, {judge:'exact'},
    {judge:'human', verdict:'supported'}]) {
    book.save(b.key, {...candidate, ...change});
    assert.equal(outcome(), 'Different criteria or judges');
  }
  book.save(b.key, {...candidate, judge:'human', verdict:'insufficient'});
  book.save(a.key, {...rule, judge:'human', verdict:'supported'});
  assert.equal(outcome(), 'Ungraded pair');
  book.save(b.key, {...candidate, judge:'human', verdict:'supported'});
  assert.equal(outcome(), 'Unchanged');
  book.save(other.key, rule);
  assert.equal(outcome(), 'Ambiguous versions');
  book.save(other.key, {judge:'exclude',reason:'Unrelated'});
  assert.equal(outcome(), 'Unchanged');
});

test('invalid edits never replace saved grades or create implicit passes', () => {
  const span = original().at(-1), book = createNotebook([span]);
  book.save(span.key, rule);
  const stored = book.get(span.key);
  for (const edit of [{task:''},{rubric:' '},{criterion:' '},{expected:''},{expected:'x'.repeat(8193)},
    {version:'C'},{judge:'regex'},{judge:['human']},{judge:'human', verdict:'unknown'}]) {
    assert.throws(() => book.save(span.key, {...rule, ...edit}));
    assert.equal(book.get(span.key), stored);
  }
});

test('notebook state never mutates source spans, leaks into a branch or survives a new book', () => {
  const spans = original(), current = spans.at(-1);
  const before = serializeBranch(spans, spans[0].key);
  const book = createNotebook(spans);
  book.save(current.key, {...rule, expected:'private-expected', task:'private-task', rubric:'private-rubric'});
  assert.deepEqual(spans, original());
  assert.equal(serializeBranch(spans, spans[0].key), before);
  assert.doesNotMatch(JSON.stringify(book.report()), /private-expected|private-rubric|The fixture passes/);
  assert.equal(createNotebook(spans).get(current.key), undefined);
});
