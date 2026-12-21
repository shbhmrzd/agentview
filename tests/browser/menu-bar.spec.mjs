import {appendFile} from 'node:fs/promises';
import {join} from 'node:path';
import {test, expect, lines} from './verification-server.mjs';

const old = '2020-06-15T12:00:00Z'; // Localized timestamps stay in 2020 in every time zone.
const session = (id, parent_thread_id) => ({type:'session_meta', timestamp:old, payload:{id, parent_thread_id, cwd:'/demo/project'}});
const item = payload => ({type:'response_item', timestamp:old, payload});
const failed = call_id => [
  item({type:'function_call', name:'exec_command', call_id, arguments:'{"cmd":"private-command"}'}),
  item({type:'function_call_output', call_id, output:'{"exit_code":2,"output":"PRIVATE_OUTPUT"}'}),
];

async function fixture(page, dashboard, calls = failed('late-child-call')) {
  const dir = await dashboard({
    'rollout-parent.jsonl':[session('parent')],
    'rollout-child.jsonl':[session('child', 'parent'),
      ...Array.from({length:220}, () => item({type:'message', role:'assistant', content:'Progress'})),
      ...calls],
    'rollout-other.jsonl':[session('other'), ...failed('other-call')],
  }, false);
  await expect(page.locator('#attention-count')).toHaveText('2');
  const origin = new URL(page.url()).origin;
  const token = await page.evaluate(() => {
    const value = sessionStorage.getItem('agentview-token');
    sessionStorage.clear();
    localStorage.clear();
    return value;
  });
  const childTarget = async () => {
    const response = await page.request.get(origin + '/api/sessions', {headers:{Authorization:'Bearer ' + token}});
    return (await response.json()).sessions.find(s => s.session_id === 'child').menu_target;
  };
  const target = await childTarget();
  expect(target).toMatch(/^[a-f0-9]{32}$/);
  // A menu click opens a fresh document, with no saved tour preference or token.
  await page.goto('about:blank');
  return {dir, childTarget, target, link:origin + '/#token=' + token + '&failure='};
}

test('menu opens only the old child’s failure history, even after a transient disconnect', async ({page, dashboard}) => {
  await page.setViewportSize({width:1280, height:720});
  const {link, target} = await fixture(page, dashboard);
  // The dashboard scopes activity by observed file modification, not record time.
  // Move the browser two days ahead so these files fall outside its default filter.
  await page.clock.setFixedTime(new Date(Date.now() + 48 * 60 * 60 * 1000));
  await page.route('**/api/sessions', route => route.abort(), {times:1});
  const reads = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history') reads.push(url.searchParams.get('kind'));
  });
  await page.goto(link + target);
  await expect(page.locator('#detail-id')).toHaveText('child');
  expect(new URL(page.url()).hash).toBe('');
  await expect(page.locator('#window')).toHaveValue('all');
  await expect(page.locator('#event-type')).toHaveValue('recorded-failures');
  const results = page.locator('#timeline details.tool-result');
  await expect(results).toHaveCount(1);
  expect(await results.first().evaluate(node => node.dataset.callID)).toBe('late-child-call');
  await expect(page.locator('#timeline')).not.toContainText(/private-command|PRIVATE_OUTPUT/);
  const summary = results.locator(':scope > summary');
  await expect(summary).toBeInViewport({ratio:1});
  expect(await page.locator('#timeline').evaluate(node => node.scrollTop)).toBe(0);
  await expect(summary).toContainText('Exit 2');
  await expect(summary).toContainText('Request matched');
  await expect(summary.locator('time')).toContainText('2020');
  await expect(page.locator('.failure-overview')).toContainText('Retry unknown');
  await summary.click();
  await expect(results.getByRole('button', {name:'Find request record'})).toBeVisible();
  await expect(results.locator('.paired-request > summary')).toHaveText('Matched request metadata');
  expect(reads).toEqual(['recorded-failures']);
  await expect(page.locator('#tour-dialog')).toBeHidden();

  await page.locator('.session-row').filter({hasText:'other'}).click();
  await expect(page.locator('#detail-id')).toHaveText('other');
  await page.waitForResponse('**/api/sessions');
  await expect(page.locator('#detail-id')).toHaveText('other');
  await expect(page.locator('#event-type')).toHaveValue('all');
  // The menu bypass is document-local and the link is consumed on open.
  await page.reload();
  await expect(page.locator('#tour-dialog')).toBeVisible();
});

test('an older link never silently follows a changed failure or opens an unrelated conversation', async ({page, dashboard}) => {
  const {dir, childTarget, target, link} = await fixture(page, dashboard);
  await appendFile(join(dir,'rollout-child.jsonl'), lines(failed('replacement')));
  await expect.poll(async () => {
    const next = await childTarget();
    return next !== target && /^[a-f0-9]{32}$/.test(next);
  }).toBe(true);
  await page.goto(link + target);
  await expect(page.locator('#notice')).toContainText('failure link is invalid or out of date');
  await page.waitForResponse('**/api/sessions');
  await expect(page.locator('#selected-detail')).toBeHidden();
  await expect(page.locator('#tour-dialog')).toBeHidden();
  expect(new URL(page.url()).hash).toBe('');
  await page.locator('.session-row').filter({hasText:'other'}).click();
  await expect(page.locator('#detail-id')).toHaveText('other');
  await expect(page.locator('#notice')).not.toContainText('failure link');
});

test('invalid, repeated and ambiguous failure targets never trigger a history read', async ({page, dashboard}) => {
  const {link, target} = await fixture(page, dashboard);
  const reads = [];
  page.on('request', request => {
    if (new URL(request.url()).pathname === '/api/history') reads.push(request.url());
  });
  for (const suffix of ['bad-value', target + '&failure=' + target, target]) {
    if (suffix === target) {
      await page.route('**/api/sessions', async route => {
        const response = await route.fetch();
        const json = await response.json();
        json.sessions.find(s => s.session_id === 'other').menu_target = target;
        await route.fulfill({response, json});
      });
    }
    await page.goto(link + suffix);
    await expect(page.locator('#notice')).toContainText('failure link is invalid or out of date');
    await expect(page.locator('#selected-detail')).toBeHidden();
    await expect(page.locator('#tour-dialog')).toBeHidden();
    expect(new URL(page.url()).hash).toBe('');
    await page.goto('about:blank');
  }
  expect(reads).toEqual([]);
});

test('a frozen failure page stays distinct from the last indexed failure and later appends', async ({page, dashboard}) => {
  const undated = failed('undated');
  delete undated[1].timestamp;
  const calls = Array.from({length:200}, (_, i) => failed('same-time-' + i)).flat();
  const {dir, link, target} = await fixture(page, dashboard, [...calls, ...undated]);
  await page.goto(link + target);
  const index = page.locator('.failure-index');
  const pageInfo = page.locator('.failure-page');
  const cards = page.locator('#timeline .failure-card');
  await expect(index).toContainText('201 indexed failures');
  await expect(index).toContainText('Last in source order · Tool failure · Time unknown');
  await expect(pageInfo).toContainText('Page 1 · 200 shown in source order · More pages available');
  expect(await cards.first().evaluate(node => node.dataset.callID)).toBe('same-time-0');
  await expect(cards.first().locator('time')).toContainText('2020');
  await page.locator('#next-history').click();
  await expect(pageInfo).toContainText('Page 2 · 1 shown in source order · End of read');
  await expect(cards).toHaveCount(1);
  await expect(cards.locator('time')).toHaveText('Time unknown');

  const later = failed('later');
  later[1].payload.output = '{"exit_code":0,"output":"PRIVATE_OUTPUT"}';
  await appendFile(join(dir, 'rollout-child.jsonl'), lines([...later, ...failed('new-failure')]));
  await expect(page.locator('#failure-changed')).toBeVisible();
  await expect(index).toContainText('201 indexed failures');
  await expect(pageInfo).toContainText('Page 2');
  await expect(page.locator('#timeline')).not.toContainText(/private-command|PRIVATE_OUTPUT|succeeded|resolved/i);
  await page.locator('#refresh-history').click();
  await expect(index).toContainText('202 indexed failures');
  await expect(page.locator('#failure-changed')).toBeHidden();
  await expect(pageInfo).toContainText('Page 1');
});

test('failure evidence fits a narrow dark view and keeps hook and API errors separate from tool results', async ({page, dashboard}) => {
  const system = {type:'system', sessionId:'claude', timestamp:old};
  await dashboard({'session.jsonl': [
    {...system, subtype:'api_error', error:'HIDDEN_API'},
    {...system, timestamp:'invalid', subtype:'stop_hook_summary', hookErrors:['HIDDEN_HOOK']},
  ]}, false, 'claude');
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390, height:844});
  await page.locator('#attention-open').click();
  await page.locator('.attention-view').click();
  const timeline = page.locator('#timeline');
  await expect(timeline.locator('.failure-card h3')).toHaveText([/API error · .*2020/, 'Hook failure · Time unknown']);
  await expect(timeline).not.toContainText(/HIDDEN_|Retry unknown|Request matched/);
  expect(await timeline.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
});

test('the Mac inbox, targeted failure history and Needs attention share only the latest eligible finding', async ({page, dashboard}) => {
  const {link, target, dir} = await fixture(page, dashboard);
  const token = new URLSearchParams(link.split('#')[1]).get('token');
  const desktop = {[target]:false};
  const writes = [];
  let status = 200;
  // Keep real session reads and history. Simulate only the native decision
  // projection and write acknowledgement on platforms without the Mac app.
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch();
    const json = await response.json();
    json.desktop_reviews = desktop;
    await route.fulfill({response, json});
  });
  await page.route('**/api/desktop-review', async route => {
    const request = route.request();
    expect(request.method()).toBe('POST');
    expect(request.headers().authorization).toBe('Bearer ' + token);
    expect(request.headers()['content-type']).toBe('application/json');
    const body = request.postDataJSON();
    writes.push(body);
    if (status === 200) desktop[body.target] = body.reviewed;
    await route.fulfill({status, json:{}});
  });
  await page.goto(link + target);
  const control = page.locator('#failure-review');
  const toggle = control.getByRole('button');
  const count = page.locator('#attention-count');
  await expect(toggle).toHaveText('Mark reviewed');
  await toggle.click();
  await expect(toggle).toHaveText('Reopen');
  await expect(count).toHaveText('1');
  expect(writes).toEqual([{target, reviewed:true}]);

  await page.locator('#attention-open').click();
  await expect(page.locator('.attention-source')).toContainText('This tab only');
  await page.locator('.attention-mark').click();
  await expect(count).toHaveText('0');
  expect(writes).toHaveLength(1);
  await page.locator('#attention-reviewed').click();
  const row = page.locator('.attention-source').filter({hasText:'Mac inbox'});
  await row.getByRole('button', {name:'Reopen'}).click();
  await expect(count).toHaveText('1');
  expect(writes[1]).toEqual({target, reviewed:false});
  await page.locator('#attention-close').click();
  await expect(toggle).toHaveText('Mark reviewed');

  desktop[target] = true; // A decision made in the native inbox.
  await expect(toggle).toHaveText('Reopen');
  await expect(count).toHaveText('0');
  status = 503;
  await toggle.click();
  await expect(control).toContainText('Could not confirm');
  await expect(toggle).toHaveText('Reopen');
  await expect(count).toHaveText('0');
  status = 409;
  await toggle.click();
  await expect(control).toContainText('finding changed');
  await expect(toggle).toHaveText('Reopen');

  await appendFile(join(dir,'rollout-child.jsonl'), lines(failed('new-failure')));
  await expect(page.locator('#failure-changed')).toBeVisible();
  await expect(toggle).toBeHidden();
  await expect(count).toHaveText('1');
  expect(writes).toHaveLength(4);
});
