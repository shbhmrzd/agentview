import {test, expect} from './trace-server.mjs';

function watchRequests(page) {
  const sent = [];
  page.on('request', request => {
    if (request.method() !== 'GET' || ['document', 'fetch', 'xhr'].includes(request.resourceType())) {
      sent.push(request.method() + ' ' + request.resourceType());
    }
  });
  return sent;
}

test('a check belongs to one answer and is cleared on edits or a different span', async ({explorer: page}) => {
  const sent = watchRequests(page);
  const spans = page.locator('#spans button');
  await spans.last().click();
  const panel = page.locator('.trc-checks');
  await panel.locator('summary').click();
  const expected = panel.getByLabel('Expected text');
  const run = panel.getByRole('button', {name: 'Run check'});
  const result = panel.locator('[role="status"]');

  await run.click();
  await expect(result).toContainText('Insufficient evidence');
  await expected.fill('The fixture passes 10% but the assertion expects 20%.');
  await expect(result).toBeEmpty();
  await run.click();
  await expect(result).toContainText('Contradicted');
  await panel.getByLabel('Match rule').selectOption('contains');
  await expect(result).toBeEmpty();
  await run.click();
  await expect(result).toContainText('Supported');
  await expect(panel).toContainText('resourceSpans[0].scopeSpans[0].spans[7]');
  await expected.fill('A different expectation');
  await expect(result).toBeEmpty();

  await spans.nth(3).click();
  await panel.locator('summary').click();
  await expect(result).toContainText('Insufficient evidence');
  await expect(panel.locator('textarea')).toHaveCount(0);
  await spans.last().click();
  await panel.locator('summary').click();
  await expect(expected).toHaveValue('');
  await expect(result).toBeEmpty();
  expect(sent).toEqual([]);
});

test('a local import needs explicit content opt-in before its model answer can be checked', async ({explorer: page}) => {
  const sent = watchRequests(page);
  const answer = 'PRIVATE_ANSWER <em>example</em>';
  const output = JSON.stringify([{role: 'assistant', finish_reason: 'stop', parts: [{type: 'text', content: answer}]}]);
  const span = {
    traceId: '1'.repeat(32), spanId: '2'.repeat(16), name: 'Synthetic response',
    startTimeUnixNano: '1000000000', endTimeUnixNano: '1100000000', status: {code: 1},
    attributes: [
      {key: 'gen_ai.operation.name', value: {stringValue: 'chat'}},
      {key: 'gen_ai.output.messages', value: {stringValue: output}},
    ],
  };
  const buffer = Buffer.from(JSON.stringify({resourceSpans: [{scopeSpans: [{spans: [span]}]}]}));
  const load = name => page.locator('#trace-file').setInputFiles({name, mimeType: 'application/json', buffer});
  const panel = page.locator('.trc-checks');
  const consent = page.locator('#with-content');
  await expect(consent).not.toBeChecked();
  await load('metadata.json');
  await expect(page.locator('#spans button')).toHaveCount(1);
  await panel.locator('summary').click();
  await expect(panel.getByRole('status')).toContainText('Insufficient evidence');
  await expect(panel.locator('textarea')).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText('PRIVATE_ANSWER');

  await consent.check();
  await load('content.json');
  await expect(page.locator('body')).toContainText(answer);
  await panel.locator('summary').click();
  await panel.getByLabel('Expected text').fill(answer);
  await panel.getByRole('button', {name: 'Run check'}).click();
  await expect(panel.getByRole('status')).toContainText('Supported');
  await expect(panel).toContainText(span.spanId);
  expect(sent).toEqual([]);
});
