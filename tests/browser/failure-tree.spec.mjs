import {appendFile, readFile} from 'node:fs/promises';
import {join} from 'node:path';
import {expect, lines, test} from './verification-server.mjs';

async function family() {
  const files = {};
  for (const agent of ['cart','checkout','delivery','review']) {
    const name = 'rollout-' + agent + '.jsonl';
    const url = new URL('../../testdata/failure-tree/' + name, import.meta.url);
    files[name] = (await readFile(url, 'utf8')).trim().split('\n').map(row => JSON.parse(row));
  }
  return files;
}

async function openTree(page) {
  await page.locator('#agents-tab').click();
  await expect(page.locator('.replay-open').first()).toBeAttached();
  await page.locator('#failure-tree-open').click();
  const dialog = page.getByRole('dialog', {name:'Failure tree'});
  await expect(dialog).toBeVisible();
  return dialog;
}

test('a verified two-hop return leads to a possible claim conflict despite a sibling pass', async ({page,dashboard}, info) => {
  await page.setViewportSize({width:1440,height:1140});
  await dashboard(await family());
  const dialog = await openTree(page);
  const evidence = dialog.locator('#ft-evidence');
  const path = dialog.locator('#ft-path');
  await expect(dialog.locator('#ft-status')).toContainText('4 agents · 2 failures · 1 possible conflict');
  await expect(dialog.locator('.ft-agent')).toHaveCount(4);
  await expect(path).toContainText('Possible claim conflict');
  await expect(path.locator('.ft-hop')).toHaveCount(2);
  await expect(evidence).toContainText('TestFreeDelivery');
  await expect(path.locator('[data-kind=completion]')).toHaveCount(2);
  const comparison = path.locator('.ft-compare');
  await expect(comparison).toContainText('Main agent');
  await expect(comparison).toContainText('All tests passed.');
  await page.screenshot({path:info.outputPath('failure-tree.png')});
  await evidence.getByText('Raw result').click();
  await expect(evidence.locator('details[open] pre')).toContainText('"exit_code":1');
  await comparison.click();
  await expect(evidence).toContainText('All tests passed.');
  for (const [kind, snippet] of [
    ['request','go test ./cart'], ['launch','Run the cart test suite'],
    ['answer','TestFreeDelivery failed'], ['completion','Sender: delivery'], ['claim','All tests passed.'],
  ]) {
    await path.locator('[data-kind=' + kind + ']').first().click();
    await expect(evidence).toContainText(snippet);
  }
  await dialog.locator('.ft-failure[data-tone=success]').click();
  await expect(path).toContainText('Matching retry succeeded');
  await expect(comparison).toHaveCount(0);
  await expect(path.locator('.ft-hop')).toHaveCount(1);
  await path.locator('[data-kind=retry-result]').click();
  await expect(evidence).toContainText('Exit 0');
  await evidence.getByRole('button', {name:'Open agent history'}).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('#detail-id')).toHaveText('review');
  await expect(page.locator('#timeline')).toContainText('I reran the cart tests successfully.');
});

test('a counted worker failure stays selected across reads and cannot be replaced by a sibling', async ({page,dashboard}) => {
  const files = await family();
  await dashboard(files);
  await page.locator('#attention-open').click();
  await expect(page.locator('.attention-view')).toHaveCount(2);
  await page.locator('.attention-view').first().click();
  const card = page.locator('.failure-card').first();
  await card.locator(':scope > summary').click();
  const button = card.getByRole('button',{name:'Trace across agents'});
  const worker = await page.locator('#detail-id').textContent();
  expect(['delivery','review']).toContain(worker);
  await button.click();
  const dialog = page.locator('#failure-tree');
  await expect(dialog.locator('#ft-evidence')).toContainText(worker);
  await expect(dialog.locator('.ft-hop')).toHaveCount(worker === 'delivery' ? 2 : 1);
  await page.route('**/api/history?*consequences=1', async route => {
    const response = await route.fetch();
    const json = await response.json();
    if (json.source.path.endsWith('rollout-' + worker + '.jsonl'))
      for (const event of json.events) delete event.failure_ref;
    await route.fulfill({response,json});
  });
  await dialog.locator('#ft-reload').click();
  await expect(dialog.locator('#ft-status')).toContainText('could not be matched');
  await expect(dialog.locator('.ft-failure')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(button).toBeFocused();
});

test('launch alone leaves the whole path unverified and a changed child invalidates the read', async ({page,dashboard}, info) => {
  const files = await family();
  // The middle agent handed off an answer, but its own worker has no matching final answer yet.
  const missing = files['rollout-delivery.jsonl'].splice(-1);
  const dir = await dashboard(files);
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390,height:844});
  const dialog = await openTree(page);
  await expect(dialog.locator('#ft-status')).toContainText('0 possible conflicts');
  const target = dialog.locator('.ft-failure[data-tone=warning]');
  await target.click();
  await expect(dialog.locator('#ft-path')).toContainText('Launch receipt only');
  await expect(dialog.locator('#ft-path')).toContainText('Claim order unverified');
  await expect(dialog.locator('.ft-compare')).toHaveCount(0);
  expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  await page.screenshot({path:info.outputPath('failure-tree-mobile.png')});
  await appendFile(join(dir,'rollout-delivery.jsonl'), lines(missing));
  await expect(dialog.locator('#ft-status')).toContainText('changed');
  await expect(dialog.locator('#ft-evidence')).toHaveCount(0);
  await dialog.locator('#ft-reload').click();
  await expect(dialog.locator('#ft-status')).toContainText('1 possible conflict');
});

test('metadata-only mode explains the opt-in without fetching any histories', async ({page,dashboard}) => {
  await dashboard(await family(), false);
  const reads = [];
  page.on('request', request => {
    if (request.url().includes('/api/history?')) reads.push(request);
  });
  const dialog = await openTree(page);
  await expect(dialog).toContainText('agentview serve --include-content');
  await expect(dialog).not.toContainText(/TestFreeDelivery|go test|All tests passed/);
  await expect(dialog.locator('#ft-reload')).toBeHidden();
  expect(reads).toHaveLength(0);
});

test('cancelling a read discards late evidence and permits a fresh investigation', async ({page,dashboard}) => {
  await dashboard(await family());
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/api/history?*consequences=1', async route => {
    await gate;
    await route.abort().catch(() => {});
  }, {times:1});
  const started = page.waitForRequest('**/api/history?*consequences=1');
  const dialog = await openTree(page);
  await started;
  try {
    await dialog.getByRole('button',{name:'Cancel read'}).click();
    await expect(dialog.locator('#ft-status')).toContainText('cancelled');
    await expect(dialog.locator('.ft-agent')).toHaveCount(0);
  } finally {
    release();
  }
  await dialog.locator('#ft-reload').click();
  await expect(dialog.locator('.ft-agent')).toHaveCount(4);
});

for (const matched of [true,false]) {
  test('Claude shared session ID with ' + (matched ? 'a matching' : 'an unmatched') + ' completed return', async ({page,dashboard}) => {
    const text = text => ({type:'text',text});
    const row = (type,block,extra={}) => ({type,sessionId:'main',cwd:'/demo/cart',message:{content:[block]},...extra});
    const child = {agentId:'pricing'};
    const output = 'The price test failed.';
    await dashboard({
      'main.jsonl':[
        row('user',text('Check pricing')),
        row('assistant',{type:'tool_use',id:'call',name:'Agent',input:{prompt:'Test the price'}}),
        row('user',{type:'tool_result',tool_use_id:'call',is_error:false,
          content:[text(output),text('agentId: pricing')]},{toolUseResult:{...child,status:'completed',
          content:[text(output)],totalTokens:100,totalToolUseCount:1,totalDurationMs:13}}),
        row('assistant',text('All tests passed.'))],
      'main/subagents/agent-pricing.jsonl':[
        row('user',text('Test the price'),child),
        row('assistant',{type:'tool_use',id:'test',name:'Bash',input:{command:'go test ./...'}},child),
        row('user',{type:'tool_result',tool_use_id:'test',is_error:true,content:'FAIL  example/cart  0.01s'},child),
        row('assistant',text(matched ? output : 'Further changes are pending.'),child)],
    },true,'claude');
    const dialog = await openTree(page);
    await expect(dialog.locator('.ft-agent')).toHaveCount(2);
    await expect(dialog.locator('#ft-path')).toContainText(matched ? 'Possible claim conflict' : 'Return unmatched');
    await expect(dialog.locator('[data-kind=answer]')).toHaveCount(matched ? 1 : 0);
    await dialog.locator('[data-kind=claim]').click();
    await expect(dialog.locator('#ft-evidence')).toContainText('All tests passed.');
  });
}

test('missing worker transcripts leave a visible gap instead of an all-clear', async ({page,dashboard}) => {
  const files = await family();
  delete files['rollout-delivery.jsonl'];
  delete files['rollout-review.jsonl'];
  await dashboard(files);
  const dialog = await openTree(page);
  await expect(dialog.locator('.ft-gaps')).toBeVisible();
  await expect(dialog.locator('.ft-gaps')).toHaveAttribute('open', '');
  await expect(dialog.locator('#ft-status')).toContainText('coverage gaps');
  await expect(dialog.locator('.ft-compare')).toHaveCount(0);
});

test('a complete tree without failures makes no claim of overall success', async ({page,dashboard}) => {
  const files = await family();
  for (const name of ['delivery','review']) files['rollout-' + name + '.jsonl'].splice(2,2);
  await dashboard(files);
  const dialog = await openTree(page);
  await expect(dialog.locator('#ft-status')).toContainText('No recorded failures found across 4 agents');
  await expect(dialog.locator('.ft-gaps')).toHaveCount(0);
  await expect(dialog.locator('.ft-failure')).toHaveCount(0);
});
