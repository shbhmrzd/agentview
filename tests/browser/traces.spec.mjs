import {test, expect} from './trace-server.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';

function upload(page, text) {
  return page.locator('#trace-file').setInputFiles({
    name: 'trace.json', mimeType: 'application/json', buffer: Buffer.from(text)
  });
}

test('walk a failure to a linked retry and the recorded answer, then replay by keyboard', async ({explorer: page}) => {
  const steps = page.locator('#spans button');
  await expect(steps).toHaveCount(8);
  await expect(page.locator('#metrics')).toContainText('670 ms');
  await expect(page.locator('#details')).toContainText('Artifact missing');
  await page.getByRole('button', {name:/Linked from.*Retry/}).click();
  await expect(page.locator('#details')).toContainText('unit/test.log');
  await expect(page.locator('#details')).toContainText('900');
  await page.getByRole('button', {name:/Parent.*Review test/}).click();
  await expect(page.locator('#details')).toContainText('Anthropic');
  await steps.last().click();
  await expect(page.locator('#details')).toContainText('OpenAI');
  await expect(page.locator('#details')).toContainText('No rerun is recorded');
  await page.getByText('Source evidence').click();
  await expect(page.locator('.source')).toContainText('spans[7]');
  await page.locator('#step').press('Home');
  await expect(steps.first()).toBeVisible();
  await expect(steps.nth(1)).not.toBeVisible();
  await page.locator('#step').press('ArrowRight');
  await expect(page.locator('#count')).toHaveText('2 of 8');
  await page.locator('#find-error').click();
  await expect(steps.nth(3)).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('#count')).toHaveText('4 of 8');
  await page.locator('#all').click();
  await expect(steps.last()).toBeVisible();
});

test('private content is opt-in for one import, markup stays text and imports stay local', async ({explorer: page}) => {
  const requests = [];
  page.on('request', request => requests.push(request.url()));
  const data = demoTrace.replace('Read build log','<strong>PRIVATE</strong>');
  await upload(page, data);
  await expect(page.locator('#mode')).toContainText('Metadata only');
  await expect(page.locator('body')).not.toContainText('PRIVATE');
  await expect(page.locator('body')).not.toContainText('Artifact missing');
  await page.locator('#with-content').check();
  await upload(page, data);
  await expect(page.locator('#details h3')).toHaveText('<strong>PRIVATE</strong>');
  await expect(page.locator('#details h3 strong')).toHaveCount(0);
  await expect(page.locator('#with-content')).not.toBeChecked();
  await upload(page, data);
  await expect(page.locator('#mode')).toContainText('Metadata only');
  await expect(page.locator('body')).not.toContainText('PRIVATE');
  await upload(page, 'not-json-PRIVATE');
  await expect(page.locator('#error')).toBeVisible();
  await expect(page.locator('body')).not.toContainText('PRIVATE');
  await expect(page.locator('#mode')).toContainText('Metadata only');
  expect(requests).toEqual([]);
});

test('trace selector isolates repeated IDs and a link can cross traces without merging them', async ({explorer: page}) => {
  const doc = JSON.parse(demoTrace);
  const spans = doc.resourceSpans[0].scopeSpans[0].spans;
  const traceId = 'a'.repeat(32);
  const row = {...spans[3],traceId,parentSpanId:'b'.repeat(16),links:[{traceId:spans[3].traceId,spanId:spans[3].spanId}]};
  spans.push(row);
  await upload(page, JSON.stringify(doc));
  await page.locator('#trace').selectOption(traceId);
  await expect(page.locator('#spans button')).toHaveCount(1);
  await expect(page.locator('#coverage')).toContainText('parent is missing');
  await expect(page.locator('#details')).toContainText('Parent unavailable');
  await page.getByRole('button',{name:/Links to/}).click();
  await expect(page.locator('#spans button')).toHaveCount(8);
  await expect(page.locator('#trace')).toHaveValue(spans[3].traceId);
  await expect(page.locator('#spans button').nth(3)).toHaveAttribute('aria-current','true');
});

test('dark theme and narrow screens keep the waterfall and evidence usable', async ({explorer:page}) => {
  await page.locator('#theme-select').selectOption('dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
  await page.setViewportSize({width:390,height:844});
  await page.locator('#spans button').last().click();
  await expect(page.locator('#details')).toContainText('No rerun');
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
test('tool JSON is displayed verbatim with bounded nesting and large numbers', async ({explorer:page}) => {
  const doc = JSON.parse(demoTrace);
  const attrs = doc.resourceSpans[0].scopeSpans[0].spans[3].attributes;
  const payload = '{"large":9007199254740993,"large":1e400,"nested":' + '['.repeat(1200) + '0' + ']'.repeat(1200) + '}';
  attrs.find(attr => attr.key === 'gen_ai.tool.call.result').value.stringValue = payload;
  await page.locator('#with-content').check();
  await upload(page, JSON.stringify(doc));
  await expect(page.locator('#mode')).toContainText('Content enabled');
  expect(await page.locator('#details pre').last().textContent()).toEqual(payload);
});

test('three traces with identical ID prefixes have distinct link destinations', async ({explorer:page}) => {
  const spans = ['1','2','3'].map(n => ({
    traceId:'a'.repeat(31)+n, spanId:'b'.repeat(16), startTimeUnixNano:'10', endTimeUnixNano:'15'
  }));
  spans[0].links = spans.slice(1).map(({traceId, spanId}) => ({traceId, spanId}));
  await upload(page, JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]}));
  await expect(page.locator('#trace')).toHaveValue(spans[0].traceId);
  await expect(page.locator('#coverage')).toBeHidden();
  for (const n of [2,3]) {
    await page.getByRole('button', {name:new RegExp('Links to.*Trace ' + n)}).click();
    await expect(page.locator('#trace')).toHaveValue(spans[n-1].traceId);
    await page.getByRole('button', {name:/Linked from.*Trace 1/}).click();
  }
});
test('surface later trace errors, separate message roles and mark only clipped previews', async ({explorer:page}) => {
  const doc = JSON.parse(demoTrace);
  const spans = doc.resourceSpans[0].scopeSpans[0].spans;
  spans.unshift({...spans[0],traceId:'3'.repeat(32)});
  const final = spans.at(-1);
  const parts = [{type:'text',content:'Review.'}];
  final.attributes.find(a => a.key === 'gen_ai.input.messages').value.stringValue =
    JSON.stringify([{role:'user',parts},{role:'assistant',parts}]);
  final.attributes.find(a => a.key === 'gen_ai.output.messages').value.stringValue =
    JSON.stringify([{role:'assistant',parts:[{type:'text',content:'a'.repeat(8200)}]}]);
  await page.locator('#with-content').check();
  await upload(page, JSON.stringify(doc));
  await expect(page.locator('#trace')).toHaveValue(final.traceId);
  await expect(page.locator('#trace option').last()).toContainText('1 error');
  await page.locator('#spans button').last().click();
  await expect(page.locator('#details pre').first()).toContainText('[1 · user]');
  await expect(page.locator('#details pre').first()).toContainText('[2 · assistant]');
  await expect(page.locator('#details h4').first()).toHaveText('Input');
  await expect(page.locator('#details')).toContainText('Output · Truncated');
  await expect(page.locator('#coverage')).toContainText('File ·');
});

test('late spans retain separate positions within the last percent of the time axis', async ({explorer:page}) => {
  const template = JSON.parse(demoTrace).resourceSpans[0].scopeSpans[0].spans[0];
  const spans = [[1,100001],[99101,99201],[99801,99901]].map(([start,end],i) => ({
    ...template, spanId:String(i+1).repeat(16), startTimeUnixNano:String(start), endTimeUnixNano:String(end)
  }));
  await upload(page, JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]}));
  await expect(page.locator('#spans button')).toHaveCount(3);
  const offsets = await page.locator('.track span').evaluateAll(els => els.map(el => parseFloat(el.style.left)));
  expect(offsets[1]).toBeCloseTo(99.1);
  expect(offsets[2]).toBeCloseTo(99.8);
});

test('downloaded example is synthetic and reopens through the regular file picker', async ({explorer:page}) => {
  const pending = page.waitForEvent('download');
  await page.locator('#sample').click();
  const download = await pending;
  expect(download.suggestedFilename()).toBe('agentview-demo.otlp.json');
  await page.locator('#trace-file').setInputFiles(await download.path());
  await expect(page.locator('#mode')).toContainText('Metadata only');
  await expect(page.locator('#sample')).toBeHidden();
  await expect(page.locator('#metrics')).toContainText('670 ms');
});
