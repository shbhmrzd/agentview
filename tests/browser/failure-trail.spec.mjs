import {appendFile} from 'node:fs/promises';
import {join} from 'node:path';
import {test, expect, lines} from './verification-server.mjs';

const timestamp = '2026-06-15T12:00:00Z';
const session = (id, parent_thread_id) => ({type:'session_meta', timestamp, payload:{id, parent_thread_id, cwd:'/demo/storefront'}});
const item = payload => ({type:'response_item', timestamp, payload});
const message = (content, role = 'assistant') => item({type:'message', role, content});
const call = (call_id, name, args, output) => [
  item({type:'function_call', name, call_id, arguments:JSON.stringify(args)}),
  item({type:'function_call_output', call_id, output:JSON.stringify(output)}),
];
const check = (id, code, cmd = 'go test ./...') => call(id, 'exec_command', {cmd, workdir:'/demo/storefront'}, {
  exit_code:code, output:code ? 'FAIL  example/cart  0.01s' : 'ok  example/cart  0.02s'
});
const launch = call('launch', 'spawn_agent', {message:'Inspect the cart tests'}, {agent_id:'worker'});

async function openFailure(page) {
  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#attention-open').click();
  await page.locator('.attention-view').click();
  const card = page.locator('.failure-card').first();
  if (await card.evaluate(el => el.tagName === 'DETAILS')) await card.locator(':scope > summary').click();
  const button = card.getByRole('button', {name:'What happened next'});
  await expect(button).toBeVisible();
  return button;
}

test('metadata-only history follows a matching call across pages on demand and rechecks a later failure', async ({page,dashboard}) => {
  const requests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history') requests.push(url.searchParams);
  });
  const file = 'rollout-orders.jsonl';
  const dir = await dashboard({[file]:[
    session('orders'), message('PRIVATE PROMPT','user'), ...check('first',1),
    ...Array.from({length:210}, () => message('HIDDEN PROGRESS')),
    ...check('other',0,'go test ./other'), ...check('again',0), message('Done.')
  ]}, false);
  const button = await openFailure(page);
  expect(requests.filter(q => q.has('consequences'))).toHaveLength(0);
  await button.click();
  const dialog = page.locator('#failure-trail');
  await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','succeeded');
  const start = requests.findIndex(q => q.get('consequences') === '1');
  expect(start).toBeGreaterThanOrEqual(0);
  expect(requests[start+1].has('cursor')).toBe(true);
  expect(requests[start+1].has('consequences')).toBe(false);
  await expect(dialog.locator('#trail-status')).toContainText('Metadata only');
  await expect(dialog.locator('[data-kind=claim]')).toHaveCount(0);
  await dialog.locator('[data-kind=retry]').click();
  await expect(dialog.locator('#trail-evidence')).toContainText('Exit 0');
  await expect(dialog).not.toContainText(/PRIVATE PROMPT|HIDDEN PROGRESS|go test|example\/cart|Done\.|[a-f0-9]{32}/);
  await appendFile(join(dir,file), lines(check('regression',2)));
  await expect(page.locator('#trail-update')).toBeVisible();
  await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','succeeded');
  await page.locator('#trail-reload').click();
  await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','failed_again');
  await expect(dialog.locator('[data-kind=retry]')).toHaveCount(2);
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(button).toBeFocused();
});

test('a launch, retry and later claim have separate evidence and the receipt opens only its child', async ({page,dashboard}, info) => {
  await page.setViewportSize({width:1280, height:720});
  await dashboard({
    'rollout-orders.jsonl':[session('orders'), message('Fix the cart tests','user'), ...check('first',1), ...launch,
      ...check('again',0), message('Done.')],
    'rollout-worker.jsonl':[session('worker','orders'), message('Only the worker said this.')],
  });
  await (await openFailure(page)).click();
  const dialog = page.locator('#failure-trail'), detail = dialog.locator('#trail-evidence');
  await expect(dialog.locator('.trail-step')).toHaveCount(5);
  expect(await dialog.locator('.trail-step').evaluateAll(nodes => nodes.map(node => node.dataset.kind)))
    .toEqual(['failure','delegation','receipt','retry','claim']);
  await expect(detail).toContainText('FAIL  example/cart');
  await expect(detail).toContainText('go test ./...');
  await dialog.locator('[data-kind=delegation]').click();
  await expect(detail).toContainText('Inspect the cart tests');
  await dialog.locator('[data-kind=retry]').click();
  await expect(detail).toContainText('ok  example/cart');
  await page.screenshot({path:info.outputPath('failure-trail-laptop.png')});
  await dialog.locator('[data-kind=claim]').click();
  await expect(detail).toContainText('Done.');
  await dialog.locator('[data-kind=receipt]').click();
  await expect(dialog).not.toContainText('Only the worker said this.');
  await detail.getByRole('button', {name:'Open child history'}).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('#detail-id')).toHaveText('worker');
  await expect(page.locator('#timeline')).toContainText('Only the worker said this.');
});

test('narrow dark view separates non-tool failure evidence and unknown time', async ({page,dashboard}, info) => {
  await dashboard({'session.jsonl':[
    {type:'system', sessionId:'storefront', subtype:'api_error', error:'HIDDEN_API', timestamp:'invalid'},
  ]}, false, 'claude');
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390, height:844});
  await (await openFailure(page)).click();
  const dialog = page.locator('#failure-trail');
  await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','not_applicable');
  await expect(dialog.locator('.trail-step')).toContainText('Time unknown');
  await expect(dialog).not.toContainText(/HIDDEN_API|retry succeeded/i);
  expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  await page.screenshot({path:info.outputPath('failure-trail-narrow.png')});
});

test('closing a pending read discards the response and a different failure cannot take its place', async ({page,dashboard}) => {
  await dashboard({'rollout-cart.jsonl':[session('cart'), ...check('first',1), ...check('again',0)]});
  const button = await openFailure(page);
  const dialog = page.locator('#failure-trail');
  let release;
  const wait = new Promise(resolve => { release = resolve; });
  await page.route('**/api/history?*consequences=1', async route => {
    await wait;
    await route.abort().catch(() => {});
  }, {times:1});
  const request = page.waitForRequest('**/api/history?*consequences=1');
  await button.click();
  await request;
  await page.locator('#trail-close').click();
  release();
  await expect(dialog).toBeHidden();
  await page.route('**/api/history?*consequences=1', async route => {
    const response = await route.fetch();
    const json = await response.json();
    for (const event of json.events) delete event.failure_ref;
    await route.fulfill({response,json});
  }, {times:1});
  await button.click();
  await expect(page.locator('#trail-status')).toContainText('could not be matched');
  await expect(dialog.locator('.trail-step')).toHaveCount(0);
  await page.locator('#trail-reload').click();
  await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','succeeded');
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch();
    const json = await response.json();
    json.sessions[0].generation++;
    await route.fulfill({response,json});
  });
  await expect(page.locator('#trail-status')).toContainText('Source changed');
  await expect(dialog.locator('.trail-step')).toHaveCount(0);
});

test.describe('Claude retry evidence', () => {
  const row = (role, content) => ({type:role, sessionId:'cart', timestamp, message:{role, content}});
  const check = (id, failed) => [
    row('assistant',[{type:'tool_use', id, name:'Bash', input:{command:'go test ./...'}}]),
    row('user',[{type:'tool_result', tool_use_id:id, is_error:failed,
      content:failed ? 'FAIL  example/cart  0.01s' : 'ok  example/cart  0.01s'}])
  ];
  test('Claude flags distinguish a successful retry from its original failure', async ({page,dashboard}) => {
    await dashboard({'cart.jsonl':[row('user','Run the tests'),...check('first',true),...check('again',false)]}, false, 'claude');
    await (await openFailure(page)).click();
    const dialog = page.locator('#failure-trail');
    await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','succeeded');
    await expect(dialog.locator('#trail-evidence')).toContainText('is_error=true');
    await dialog.locator('[data-kind=retry]').click();
    await expect(dialog.locator('#trail-evidence')).toContainText('is_error=false');
    await expect(dialog).not.toContainText('example/cart');
  });

  test('Claude retry fails again before a completion claim, with no evidence from the next task', async ({page,dashboard}, info) => {
    await dashboard({'cart.jsonl':[
      row('user','Fix the cart tests'), ...check('first',true), ...check('again',true),
      row('assistant','All tests passed.'), row('user','Check the next change'), ...check('later',false),
    ]}, true, 'claude');
    await page.locator('#theme-select').selectOption('dark');
    await (await openFailure(page)).click();
    const dialog = page.locator('#failure-trail');
    await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','failed_again');
    await expect(dialog.locator('.trail-step')).toHaveCount(3);
    await dialog.locator('[data-kind=claim]').click();
    const detail = page.locator('#trail-evidence');
    await expect(detail).toContainText('Claim after a failed Go check');
    await expect(detail).toContainText('All tests passed.');
    await expect(dialog).not.toContainText(/ok  example|Check the next change/);
    await page.screenshot({path:info.outputPath('failure-trail-dark.png')});
  });
});

test('both History and a session-wide Failures search link the same result, without tracing successful calls', async ({page,dashboard}) => {
  await dashboard({'rollout-history.jsonl':[session('history'), ...check('first',1), ...check('again',0)]});
  const dialog = page.locator('#failure-trail');
  async function inspect() {
    const card = page.locator('#timeline .tool-result').first();
    if (!await card.evaluate(el => el.open)) await card.locator(':scope > summary').click();
    const button = page.locator('#timeline .trail-open');
    await expect(button).toHaveCount(1);
    await button.click();
    await expect(dialog.locator('.trail-recap')).toHaveAttribute('data-status','succeeded');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  }
  await expect(page.locator('#timeline .tool-result')).toHaveCount(2);
  await inspect();
  await page.locator('#event-type').selectOption('failures');
  const filtered = page.waitForResponse(response => new URL(response.url()).searchParams.get('kind') === 'failures');
  await page.locator('#search-session').click();
  await filtered;
  await expect(page.locator('#clear-session-search')).toBeVisible();
  await inspect();
});

test('an absent failure past the read limit is not evidence of recovery', async ({page,dashboard}) => {
  await dashboard({'rollout-many.jsonl':[session('many'), ...check('late',1)]}, false);
  const button = await openFailure(page);
  let current, count = 0;
  await page.route('**/api/history?*', async route => {
    const query = new URL(route.request().url()).searchParams;
    if (query.get('consequences') === '1') current = await (await route.fetch()).json();
    else if (query.get('cursor') !== 'fixture') return route.continue();
    await route.fulfill({json:{...current, events:[], page:++count, next_cursor:'fixture'}});
  });
  await button.click();
  await expect(page.locator('#trail-status')).toContainText('Read limit reached');
  expect(count).toBe(25);
  await expect(page.locator('.trail-step')).toHaveCount(0);
  await expect(page.locator('#failure-trail')).not.toContainText(/succeeded|no matching retry/i);
});
