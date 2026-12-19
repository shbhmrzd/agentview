import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {expect, test} from './trace-server.mjs';

const fixture = resolve('examples/openai-agents/fixture.json');
const upload = (page, doc) => page.locator('#trace-file').setInputFiles({
  name:'sdk.json', mimeType:'application/json', buffer:Buffer.from(JSON.stringify(doc)),
});

test('OpenAI SDK evidence separates the failed function, the handoff and the nested agent', async ({explorer:page}) => {
  await page.locator('#trace-file').setInputFiles(fixture);
  const spans = page.locator('#spans button'), evidence = page.locator('#details .sdk-evidence');
  await expect(page.locator('#mode')).toContainText('Metadata only');
  await expect(spans).toHaveCount(5);
  await expect(page.locator('#status')).toHaveText('Error');
  await expect(evidence).toContainText('OpenAI Agents SDK · 0.13.4');
  await expect(evidence).toContainText('function · error');
  await expect(evidence.locator('code').first()).toBeHidden();
  await evidence.locator('summary').click();
  await expect(evidence.locator('code').nth(1)).toHaveText('span_000000000000000000000002');
  await spans.filter({hasText:'handoff'}).click();
  await expect(evidence).toContainText('Recipient and delivery are unverified');
  await expect(page.locator('#status')).toHaveText('Status unset');
  const links = page.locator('#details .refs button');
  await expect(links).toHaveCount(1);
  await expect(links).toContainText('Parent');
  await spans.nth(3).click();
  await expect(evidence).toContainText('Parent IDs record nesting');
  await links.click();
  await expect(spans.first()).toHaveAttribute('aria-current','true');
  await page.locator('#demo').click();
  await expect(evidence).toHaveCount(0);
});

test('SDK import labels incomplete evidence and declines unknown mapping versions', async ({explorer:page}) => {
  const doc = JSON.parse(readFileSync(fixture, 'utf8'));
  const group = doc.resourceSpans[0].scopeSpans[0], handoff = group.spans[2];
  delete handoff.endTimeUnixNano;
  handoff.attributes.find(a => a.key === 'agentview.sdk.state').value.stringValue = 'incomplete';
  await upload(page, doc);
  await expect(page.locator('#coverage')).toContainText('Incomplete SDK');
  await page.locator('#spans button').filter({hasText:'handoff'}).click();
  await expect(page.locator('#details .sdk-evidence')).toContainText('handoff · incomplete');
  group.scope.version = 'private-invalid-version';
  await upload(page, doc);
  await expect(page.locator('#error')).toContainText('SDK mapping version');
  await expect(page.locator('body')).not.toContainText('private-invalid-version');
});
