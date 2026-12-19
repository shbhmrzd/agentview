import {checkAnswer} from './trace-checks.mjs';
import {appendEfficiency} from './efficiency.mjs';

const calls = new Set(['chat', 'generate_content', 'text_completion']);
const judges = {exact:'Exact match', contains:'Literal contains', human:'Human review'};
const labels = {supported:'Supported', contradicted:'Contradicted', insufficient:'Insufficient evidence'};
const nonblank = value => typeof value === 'string' && value.trim().length > 0;

function gap(span) {
  if (!nonblank(span.prompt) || span.inputClipped) return 'A complete user prompt is unavailable.';
  if (!nonblank(span.answer) || span.outputClipped) return 'A complete assistant answer is unavailable.';
  return '';
}

function assess(span, draft) {
  const {judge, version, expected = ''} = draft;
  const required = (value, limit, label) => {
    if (!nonblank(value) || value.length > limit) throw Error('Enter ' + label + ' (up to ' + limit + ' characters).');
    return value.trim();
  };
  if (judge === 'exclude') return {judge, reason:required(draft.reason, 256, 'an exclusion reason')};
  const task = required(draft.task, 80, 'a task ID');
  const criterion = required(draft.criterion, 256, 'a criterion');
  const rubric = required(draft.rubric, 80, 'a rubric version');
  if (!['A','B'].includes(version) || typeof judge !== 'string' || !Object.hasOwn(judges, judge)) {
    throw Error('Choose a prompt version and judge.');
  }
  if (typeof expected !== 'string' || expected.length > 8192 || (judge !== 'human' && !nonblank(expected))) {
    throw Error('Enter the expected text (up to 8,192 characters).');
  }
  const verdict = judge === 'human' ? draft.verdict : checkAnswer(span, expected, judge).verdict;
  if (typeof verdict !== 'string' || !Object.hasOwn(labels, verdict)) throw Error('Choose a human judgment.');
  return {task, criterion, rubric, version, judge, expected, verdict:gap(span) ? 'insufficient' : verdict};
}

// A and B are explicit assignments. Timestamps and text similarity never
// match tasks. A repeated assignment has no unambiguous comparison.
function comparison(entries) {
  const a = entries.filter(e => e.version === 'A'), b = entries.filter(e => e.version === 'B');
  if (a.length > 1 || b.length > 1) return {outcome:'Ambiguous versions'};
  if (!a.length || !b.length) return {outcome:'Unpaired'};
  const [before, after] = [a[0], b[0]];
  if (['criterion','rubric','judge','expected'].some(k => before[k] !== after[k])) return {outcome:'Different criteria or judges'};
  if ([before.verdict, after.verdict].includes('insufficient')) return {outcome:'Ungraded pair'};
  const outcome = before.verdict === after.verdict ? 'Unchanged' :
    before.verdict === 'supported' ? 'Regression' : 'Improvement';
  return {outcome, keys:[before.key, after.key]};
}

// One active criterion per recorded model call. Keep private expectations
// separate from imported spans, including the ones used for branch export.
export function createNotebook(spans) {
  const models = new Map(spans.filter(s => calls.has(s.operation)).map(s => [s.key, s]));
  const saved = new Map();
  function report() {
    const tasks = new Map();
    const counts = () => ({eligible:0, graded:0, supported:0});
    const total = counts(), human = counts(), checks = counts();
    let excluded = 0;
    for (const [key, item] of saved) {
      if (item.judge === 'exclude') { excluded++; continue; }
      const group = item.judge === 'human' ? human : checks;
      group.eligible++;
      if (item.verdict !== 'insufficient') group.graded++;
      if (item.verdict === 'supported') group.supported++;
      if (!tasks.has(item.task)) tasks.set(item.task, []);
      tasks.get(item.task).push({...item, key});
    }
    total.eligible = models.size - excluded;
    total.graded = human.graded + checks.graded;
    total.supported = human.supported + checks.supported;
    const pairs = Array.from(tasks, ([task, entries]) => ({task, ...comparison(entries)}));
    return {total, human, checks, excluded, pending:models.size - saved.size, pairs};
  }
  return {
    save(key, draft) {
      if (!models.has(key)) throw Error('Select a recorded model call.');
      saved.set(key, Object.freeze(assess(models.get(key), draft)));
    },
    get:key => saved.get(key),
    remove:key => saved.delete(key),
    report,
  };
}

function rate({graded, supported}) {
  return graded ? supported + '/' + graded + ' passed (' + (100 * supported / graded).toFixed(1) + '%)' : 'Pass rate unavailable';
}

function element(tag, text = '', css) {
  const node = document.createElement(tag);
  node.textContent = text;
  if (css) node.className = css;
  return node;
}

function editor(span, models, book, refresh) {
  const form = element('form');
  form.autocomplete = 'off';
  const field = (text, limit, rows = 1) => {
    const label = element('label', text);
    const control = element('textarea');
    control.rows = rows;
    control.maxLength = limit;
    control.spellcheck = false;
    control.autocapitalize = 'off';
    control.setAttribute('autocorrect','off');
    label.append(control);
    form.append(label);
    return control;
  };
  const select = (text, values) => {
    const label = element('label', text + ' ');
    const control = element('select');
    for (const [value, name] of values) {
      const option = element('option', name);
      option.value = value;
      control.append(option);
    }
    label.append(control);
    form.append(label);
    return control;
  };

  const choices = [['','Choose another call']];
  for (const other of models) {
    const item = book.get(other.key);
    if (other.key !== span.key && item?.task) choices.push([other.key, item.task + ' · ' + item.version]);
  }
  const reuse = select('Reuse criterion', choices);
  reuse.parentElement.hidden = choices.length === 1;
  const judge = select('Judge', [...Object.entries(judges), ['exclude','Exclude this case']]);
  const reason = field('Exclusion reason', 256, 2);
  const task = field('Task ID', 80);
  const version = select('Prompt version', [['A','A · Baseline'],['B','B · Candidate']]);
  const rubric = field('Rubric version', 80);
  const criterion = field('Criterion', 256, 2);
  const expected = field('Expected answer', 8192, 3);
  const verdict = select('Human judgment', [['insufficient',labels.insufficient], ['supported',labels.supported],
    ['contradicted',labels.contradicted]]);
  const actions = element('div', '', 'trc-check-actions');
  const submit = element('button', 'Save assessment'), remove = element('button', 'Remove assessment');
  submit.type = 'submit';
  remove.type = 'button';
  actions.append(submit,remove);
  const status = element('p');
  status.setAttribute('role','status');
  form.append(actions,status);
  function mode() {
    const excluded = judge.value === 'exclude';
    for (const control of [task,version,rubric,criterion,expected]) control.parentElement.hidden = excluded;
    reason.parentElement.hidden = !excluded;
    verdict.parentElement.hidden = judge.value !== 'human';
    expected.parentElement.firstChild.textContent = judge.value === 'human' ? 'Expected answer (optional)' : 'Expected answer';
  }
  function fill(item = {}, copy = false) {
    for (const [name, control] of Object.entries({task,rubric,criterion,expected,reason})) control.value = item[name] ?? '';
    version.value = copy ? (item.version === 'A' ? 'B' : 'A') : item.version ?? 'A';
    judge.value = item.judge ?? 'exact';
    verdict.value = !copy && item.judge === 'human' ? item.verdict : 'insufficient';
    mode();
  }
  function saved() {
    const item = book.get(span.key);
    remove.hidden = !item;
    delete status.dataset.verdict;
    status.textContent = '';
    if (item?.judge === 'exclude') status.textContent = 'Excluded from coverage and comparisons.';
    else if (item) {
      status.dataset.verdict = item.verdict;
      status.textContent = labels[item.verdict] + ' · ' + judges[item.judge] + ' · Rubric ' + item.rubric;
    }
  }

  fill(book.get(span.key));
  saved();
  form.oninput = event => {
    if (event.target !== verdict) verdict.value = 'insufficient';
    delete status.dataset.verdict;
    status.textContent = 'Unsaved changes. Counts reflect saved assessments.';
  };
  reuse.onchange = () => {
    if (reuse.value) fill(book.get(reuse.value), true);
    reuse.value = '';
  };
  judge.onchange = () => {
    verdict.value = 'insufficient';
    mode();
  };
  form.onsubmit = event => {
    event.preventDefault();
    try {
      book.save(span.key, {judge:judge.value, reason:reason.value, task:task.value, version:version.value,
        criterion:criterion.value, rubric:rubric.value, expected:expected.value, verdict:verdict.value});
    } catch (error) {
      delete status.dataset.verdict;
      status.textContent = error.message;
      return;
    }
    fill(book.get(span.key));
    saved();
    refresh();
  };
  remove.onclick = () => {
    book.remove(span.key);
    fill();
    saved();
    refresh();
    task.focus();
  };
  return form;
}

export function createAssessments(records, jump) {
  const book = createNotebook(records.spans);
  const models = records.spans.filter(s => calls.has(s.operation));
  const traces = new Map([...new Set(records.spans.map(s => s.traceId))].map((trace, i) => [trace, i + 1]));
  let expanded = false;
  function mount(container, row) {
    if (!models.length) return;
    const panel = element('details', '', 'assessments');
    panel.append(element('summary', 'Assessment notebook'));
    container.append(panel);
    function render() {
      if (panel.childElementCount > 1) return;
      panel.append(element('small', 'Local to this file and tab. A new import or reload clears the notebook.'));
      const output = element('div', '', 'assessment-summary');
      function refresh() {
        const {total, human, checks, pending, excluded, pairs} = book.report();
        output.replaceChildren(element('h4', 'All loaded model calls'),
          element('p', total.graded + '/' + total.eligible + ' graded · ' + rate(total)),
          element('small', total.eligible + ' eligible · ' + pending + ' unreviewed · ' + (total.eligible - total.graded - pending) +
            ' insufficient · ' + excluded + ' excluded · ' + records.omitted + ' import records omitted'));
        for (const [label, group] of [['Text checks',checks],['Human judgments',human]]) {
          if (group.eligible) output.append(element('small', label + ' · ' + group.graded + '/' + group.eligible + ' graded · ' + rate(group)));
        }
        if (pairs.length) {
          output.append(element('h4', 'Prompt versions · A → B'));
          for (const pair of pairs) output.append(element('p', pair.task + ' · ' + pair.outcome));
          output.append(element('small', 'Only matching tasks and criteria can be compared. A change cannot establish its cause.'));
          appendEfficiency(output, records, book, pairs, traces, jump);
        }
        const links = element('div', '', 'refs');
        for (const model of models) {
          const item = book.get(model.key);
          const result = !item ? 'Unreviewed' : item.judge === 'exclude' ? 'Excluded · ' + item.reason :
            item.task + ' · ' + item.version + ' · ' + labels[item.verdict];
          const link = element('button', result, 'link');
          if (item?.task) link.append(element('small', item.criterion + ' · ' + judges[item.judge] + ' · Rubric ' + item.rubric));
          link.append(element('small', 'Trace ' + traces.get(model.traceId) + ' · Span ' + model.spanId));
          link.title = model.source;
          if (model.key === row.key) link.setAttribute('aria-current','true');
          link.onclick = () => jump(model.key);
          links.append(link);
        }
        output.append(element('h4', 'Open prompt and answer evidence'), links);
      }
      if (calls.has(row.operation)) {
        panel.append(element('h4', 'Selected model call'), element('small', row.source),
          element('p', 'Save one criterion per call. Text checks are literal and case-sensitive. Message delivery is unverified.'));
        if (gap(row)) panel.append(element('p', 'Insufficient evidence. ' + gap(row), 'missing'));
        panel.append(editor(row, models, book, refresh));
      } else panel.append(element('p', 'Select a model call below. Tool status cannot establish answer quality.'));
      panel.append(output);
      refresh();
    }
    panel.ontoggle = () => {
      if (!panel.isConnected) return;
      expanded = panel.open;
      if (expanded) render();
    };
    panel.open = expanded;
    if (expanded) render();
  }
  return {mount};
}
