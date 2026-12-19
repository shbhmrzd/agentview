import {test,expect} from './trace-server.mjs';
import {readFile} from 'node:fs/promises';

const sample = 'testdata/dependency-path.synthetic.json';

test('declared join, path witnesses and excluded evidence survive partial replay', async ({explorer:page}) => {
  await page.setViewportSize({width:390,height:844});
  await page.locator('#trace-file').setInputFiles(sample);
  const panel = page.locator('#wait-analysis');
  await expect(page.locator('#metrics')).toContainText('12.5 s');
  await expect(page.locator('#metrics')).toContainText('2 excluded');
  await expect(page.locator('.track span')).toHaveCount(5);
  await expect(page.locator('body')).not.toContainText('synthetic-clock');
  await page.locator('#start').press('Enter');
  await panel.locator('summary').press('Enter');
  await expect(panel).toContainText('Longest measured dependency path · 12 s');
  await expect(panel).toContainText('4 of 7 spans on one declared clock');
  await expect(panel).toContainText('Multiple paths tie');
  await panel.getByRole('button',{name:/Step 3 · Span 5/}).press('Enter');
  await expect(page.locator('#count')).toHaveText('5 of 7');
  const details = page.locator('#details');
  await expect(details.getByRole('button',{name:/Requires finish of/})).toHaveCount(2);
  await details.getByRole('button',{name:/Requires finish of/}).first().click();
  await expect(details).toContainText('Duration10 s');
  await page.locator('#all').press('Enter');
  await expect(details).toContainText('Excluded from timing');
  await expect(details).toContainText('inherited');
  await expect(details).toContainText('48.9 s');
  await page.locator('#preview-branch').press('Enter');
  await expect(page.locator('#branch-preview')).toContainText('Dependency and clock declarations are removed');
  const saved = JSON.parse(await page.locator('#branch-json').textContent());
  expect(saved.spans[0].startMs).toBeNull();
  expect(saved.spans[0].endMs).toBeNull();
  await page.keyboard.press('Escape');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('incompatible clock domains withhold combined charts and explain the gap', async ({explorer:page}) => {
  const text = (await readFile(sample, 'utf8')).replace('synthetic-clock','another-clock');
  await page.locator('#trace-file').setInputFiles({
    name:'clock.json',mimeType:'application/json',buffer:Buffer.from(text),
  });
  const panel = page.locator('#wait-analysis');
  await panel.locator('summary').press('Enter');
  await expect(panel).toContainText('Critical path unavailable. Clock domains differ');
  await expect(panel).toContainText('Unknown recorded window');
  await expect(panel).not.toContainText('Longest measured dependency path');
  await expect(page.locator('.track span')).toHaveCount(0);
  await expect(page.locator('#details')).toContainText('Duration12.5 s');
  await expect(page.locator('body')).not.toContainText('another-clock');
});
