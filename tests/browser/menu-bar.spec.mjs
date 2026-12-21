import {appendFile} from 'node:fs/promises';
import {join} from 'node:path';
import {test, expect, lines} from './verification-server.mjs';

const old = '2020-01-01T00:00:00Z';
const session = (id, parent_thread_id) => ({type:'session_meta', timestamp:old, payload:{id, parent_thread_id, cwd:'/demo/project'}});
const item = payload => ({type:'response_item', timestamp:old, payload});
const failed = call_id => [
  item({type:'function_call', name:'exec_command', call_id, arguments:'{"cmd":"private-command"}'}),
  item({type:'function_call_output', call_id, output:'{"exit_code":2,"output":"PRIVATE_OUTPUT"}'}),
];

async function fixture(page, dashboard) {
  const dir = await dashboard({
    'rollout-parent.jsonl':[session('parent')],
    'rollout-child.jsonl':[session('child', 'parent'),
      ...Array.from({length:220}, () => item({type:'message', role:'assistant', content:'Progress'})),
      ...failed('late-child-call')],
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
