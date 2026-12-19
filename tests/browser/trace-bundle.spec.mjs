import {readFile} from 'node:fs/promises';
import {test, expect} from './trace-server.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';

function file(text) {
  return {name:'PRIVATE-FILE.json', mimeType:'application/json', buffer:Buffer.from(text)};
}

async function savePreview(page) {
  const text = await page.locator('#branch-json').textContent();
  const pending = page.waitForEvent('download');
  await page.locator('#save-branch').press('Enter');
  const download = await pending;
  expect(download.suggestedFilename()).toBe('agentview-branch.json');
  expect(await readFile(await download.path(), 'utf8')).toBe(text);
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.locator('#branch-json')).toBeEmpty();
  return text;
}

test('preview and replay the whole synthetic branch with keyboard navigation and reset', async ({explorer:page}) => {
  const rows = page.locator('#spans button');
  await expect(rows).toHaveCount(8);
  const requests = [];
  page.on('request', request => requests.push(request.url()));
  await page.locator('#start').press('Enter');
  await expect(page.locator('#count')).toHaveText('1 of 8');
  const preview = page.getByRole('button', {name:'Preview branch'});
  await preview.press('Enter');
  await expect(page.getByRole('dialog', {name:'Save a redacted branch'})).toBeVisible();
  await expect(page.locator('#branch-counts')).toContainText('8 of 8 loaded');
  await page.keyboard.press('Escape');
  await expect(preview).toBeFocused();
  await preview.press('Enter');
  const text = await savePreview(page);
  expect(JSON.parse(text).spans).toHaveLength(8);
  expect(text).not.toMatch(/discount|test\.log|Read build log|Artifact missing|179470080/);

  const choose = page.waitForEvent('filechooser');
  await page.getByRole('button', {name:'Open branch'}).press('Enter');
  await (await choose).setFiles(file(text));
  await expect(page.locator('#mode')).toContainText('Redacted branch');
  await expect(page.locator('#intro')).toContainText('additional gaps');
  await expect(page.locator('#metrics')).toContainText('670 ms');
  await expect(page.locator('#details h3')).toHaveText('span-004');
  await expect(preview).not.toBeVisible();
  await expect(page.locator('.trc-checks')).toHaveCount(0);
  await page.getByRole('button', {name:/Linked from.*span-006/}).press('Enter');
  await expect(rows.nth(5)).toHaveAttribute('aria-current','true');
  await page.getByText('Source evidence').click();
  await expect(page.locator('.source')).toContainText('Span alias');
  await expect(page.locator('.source')).not.toContainText('Unix');
  await page.locator('#step').press('Home');
  await page.locator('#next').press('Enter');
  await expect(page.locator('#count')).toHaveText('2 of 8');
  await page.locator('#all').press('Enter');
  await expect(rows.last()).toBeVisible();
  await page.getByRole('button', {name:'Return to demo'}).press('Enter');
  await expect(page.locator('#details')).toContainText('Artifact missing');
  await expect(preview).toBeVisible();
  expect(requests).toEqual([]);
});

test('branch excludes private OTLP content and distinguishes import gaps from branch scope', async ({explorer:page}) => {
  const data = JSON.parse(demoTrace.replace('Read build log','PRIVATE-NAME').replace('Artifact missing','PRIVATE-RESULT'));
  const spans = data.resourceSpans[0].scopeSpans[0].spans;
  spans.push({...spans[0]}, {});
  await page.locator('#with-content').check();
  await page.locator('#trace-file').setInputFiles(file(JSON.stringify(data)));
  await expect(page.locator('#details')).toContainText('PRIVATE-RESULT');
  await page.locator('#preview-branch').click();
  await expect(page.getByRole('dialog')).not.toContainText('PRIVATE');
  const single = JSON.parse(await page.locator('#branch-json').textContent());
  expect(single).toMatchObject({omitted:7, omittedLinks:1, omittedParent:true});
  await page.locator('#cancel-branch').click();
  await page.locator('#spans button').nth(2).click();
  await page.locator('#preview-branch').click();
  await expect(page.locator('#branch-counts')).toContainText('5 of 8 loaded');
  const text = await savePreview(page);
  expect(text).not.toContain('PRIVATE');
  expect(text).not.toContain(spans[0].traceId);
  expect(JSON.parse(text)).toMatchObject({
    originalImport:{duplicates:1, omitted:1, hasWarnings:true}, omitted:3, omittedLinks:0, omittedParent:true
  });
  await page.locator('#with-content').check();
  await page.locator('#branch-file').setInputFiles(file(text));
  await expect(page.locator('#spans button')).toHaveCount(5);
  await expect(page.locator('#with-content')).not.toBeChecked();
  await expect(page.locator('body')).not.toContainText('PRIVATE');
  await page.locator('#coverage summary').click();
  const notes = page.locator('#coverage');
  await expect(notes).toContainText('1 record omitted · 1 duplicate collapsed · warnings present');
  await expect(notes).toContainText('Loaded spans outside this branch: 3');
  await expect(notes).toContainText('parent is outside');
});

test('branch preview fits a narrow dark screen and failed imports preserve the demo', async ({explorer:page}) => {
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390,height:844});
  await page.locator('#preview-branch').click();
  await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
  await expect(page.getByRole('dialog')).toBeVisible();
  await expect(page.locator('#save-branch')).toBeInViewport({ratio:1});
  expect(await page.getByRole('dialog').evaluate(el =>
    el.scrollWidth <= el.clientWidth && document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.locator('#cancel-branch').click();
  await page.locator('#branch-file').setInputFiles(file('{"extra":"PRIVATE"}'));
  await expect(page.locator('#error')).toContainText('Invalid AgentView trace branch');
  await expect(page.locator('body')).not.toContainText('PRIVATE');
  await page.locator('#branch-file').setInputFiles(file(Buffer.alloc(256 * 1024 + 1)));
  await expect(page.locator('#error')).toContainText('256 KiB');
  await expect(page.locator('#details')).toContainText('Artifact missing');
});
