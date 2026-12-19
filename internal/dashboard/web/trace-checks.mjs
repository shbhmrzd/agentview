// Only the importer can distinguish one complete assistant answer from a tool
// result, a partial message or a display preview. Never fall back to span.output.
function hasAnswer(span) {
  return typeof span?.answer === 'string' && span.answer.trim().length > 0;
}

// Textareas normalize line endings. Preserve every other character, including
// leading and trailing spaces, in both directions of the comparison.
const lines = text => text.replace(/\r\n?/g, '\n');

export function checkAnswer(span, expected, rule = 'exact') {
  if (!hasAnswer(span)) {
    return {verdict: 'insufficient', message: 'Insufficient evidence. Select a model call with one complete text answer and content enabled.'};
  }
  if (typeof expected !== 'string' || !expected.trim()) {
    return {verdict: 'insufficient', message: 'Insufficient evidence. Enter the text you expect.'};
  }
  if (rule !== 'exact' && rule !== 'contains') {
    return {verdict: 'insufficient', message: 'Insufficient evidence. Choose a match rule.'};
  }

  const answer = lines(span.answer);
  const text = lines(expected);
  const match = rule === 'exact' ? answer === text : answer.includes(text);
  const condition = rule === 'exact' ? 'match the text exactly' : 'contain the literal text';
  return match
    ? {verdict: 'supported', message: 'Supported. The recorded answer meets this text check.'}
    : {verdict: 'contradicted', message: 'Contradicted. The recorded answer does not ' + condition + '.'};
}

export function mountChecks(container, span) {
  const element = (tag, text = '') => {
    const node = container.ownerDocument.createElement(tag);
    node.textContent = text;
    return node;
  };
  const panel = element('details');
  panel.className = 'trc-checks';
  panel.append(element('summary', 'Check answer'));
  const evidence = element('small', 'Evidence · ' + span.source + ' · Span ' + span.spanId);
  const result = element('p');
  result.setAttribute('role', 'status');
  function show({verdict, message}) {
    result.dataset.verdict = verdict;
    result.textContent = message;
  }

  if (hasAnswer(span)) {
    const form = element('form');
    form.autocomplete = 'off';
    const label = element('label', 'Expected text');
    const expected = element('textarea');
    expected.rows = 3;
    expected.spellcheck = false;
    expected.autocapitalize = 'off';
    expected.setAttribute('autocorrect', 'off');
    label.append(expected);

    const actions = element('div');
    actions.className = 'trc-check-actions';
    const rule = element('select');
    rule.setAttribute('aria-label', 'Match rule');
    for (const [value, text] of [['exact', 'Exact match'], ['contains', 'Contains']]) {
      const option = element('option', text);
      option.value = value;
      rule.append(option);
    }
    const run = element('button', 'Run check');
    run.type = 'submit';
    actions.append(rule, run);
    form.append(label, actions, result, element('small',
      'Local, case-sensitive text comparison only. A match cannot establish factual accuracy or tool success.'));
    form.addEventListener('submit', event => {
      event.preventDefault();
      show(checkAnswer(span, expected.value, rule.value));
    });
    form.addEventListener('input', () => {
      delete result.dataset.verdict;
      result.textContent = '';
    });
    panel.append(form);
  } else {
    show(checkAnswer(span));
    panel.append(result);
  }
  panel.append(evidence);
  container.append(panel);
  return panel;
}
