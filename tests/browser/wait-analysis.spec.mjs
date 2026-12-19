import {test,expect} from './trace-server.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';
import {parseOTLP} from '../../internal/dashboard/web/otlp.mjs';
import {serializeBranch} from '../../internal/dashboard/web/trace-bundle.mjs';

function file(text) {
  return {name:'workflow.json',mimeType:'application/json',buffer:Buffer.from(text)};
}

test('whole workflow coverage survives partial replay and links to the underlying interval', async ({explorer:page}) => {
  const panel = page.locator('#wait-analysis');
  await page.locator('#start').press('Enter');
  await expect(page.locator('#count')).toHaveText('1 of 8');
  await panel.locator('summary').press('Enter');
  await expect(panel).toContainText('4.8 s recorded window');
  await expect(panel).toContainText('Includes spans hidden by replay');
  await expect(panel).toContainText('recorded Unix timestamps');
  await expect(panel.locator('dd')).toHaveText(['870 ms','2.33 s','Unknown','670 ms','930 ms']);
  await expect(panel).toContainText('Critical path unavailable');
  await expect(panel).toContainText('Peak · 2 calls at +1.21 s');
  await panel.getByRole('button',{name:/Longest tool call/}).press('Enter');
  await expect(page.locator('#count')).toHaveText('5 of 8');
  await expect(page.locator('#details h3')).toHaveText('List artifacts');
  await page.getByText('Source evidence').click();
  await expect(page.locator('.source')).toContainText('spans[4]');
  await expect(page.locator('.source')).toContainText('Start (Unix ns)');
  await expect(page.locator('.source')).toContainText('End (Unix ns)');
});

test('metadata cannot identify named waits and an error or clock gap never proves a join', async ({explorer:page}) => {
  const panel = page.locator('#wait-analysis');
  const data = JSON.parse(demoTrace);
  const rows = data.resourceSpans[0].scopeSpans[0].spans;
  rows[3].attributes.find(a => a.key === 'gen_ai.tool.name').value.stringValue = 'wait_agent';
  rows[3].name = 'PRIVATE-WAIT-NAME';
  delete rows[6].endTimeUnixNano;
  rows[2].endTimeUnixNano = rows[3].endTimeUnixNano;
  const input = file(JSON.stringify(data));
  await page.locator('#trace-file').setInputFiles(input);
  await expect(page.locator('#mode')).toContainText('Metadata only');
  await panel.locator('summary').click();
  await expect(panel).toContainText('Wait time is unknown');
  await expect(panel).toContainText('Some tool names are unavailable');
  await expect(panel).toContainText('Complete intervals: 7 of 8');
  await expect(panel).toContainText('Clocks may differ');
  await page.locator('#with-content').check();
  await page.locator('#trace-file').setInputFiles(input);
  await expect(page.locator('#details')).toContainText('PRIVATE-WAIT-NAME');
  await panel.locator('summary').click();
  await expect(panel).not.toContainText('PRIVATE');
  await expect(panel.locator('dd').nth(2)).toHaveText('160 ms');
  await expect(panel).toContainText('Named waits including overlap · 830 ms');
  await expect(panel).toContainText('cannot establish blocking time or a successful join');
  await panel.getByRole('button',{name:/Longest named wait/}).click();
  await expect(page.locator('#status')).toHaveText('Error');
});

test('redacted branches use relative clocks and bounded examples on a small screen', async ({explorer:page}) => {
  const records = parseOTLP(demoTrace);
  const text = serializeBranch(records.spans,records.spans[2].key,records);
  await page.setViewportSize({width:390,height:844});
  await page.locator('#branch-file').setInputFiles(file(text));
  await expect(page.locator('#mode')).toContainText('Redacted branch');
  const panel = page.locator('#wait-analysis');
  await panel.locator('summary').click();
  await expect(panel).toContainText('Whole redacted branch · relative milliseconds');
  await expect(panel).toContainText('2.87 s recorded window');
  await expect(panel).not.toContainText('Unix');
  await expect(panel).toContainText('See coverage notes');
  expect(await panel.locator('button').count()).toBeLessThanOrEqual(5);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await panel.getByRole('button',{name:/Overlapping tool call/}).first().click();
  await expect(page.locator('#details h3')).toHaveText('span-002');
});
