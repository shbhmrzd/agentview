import {test as base, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {appendFile, mkdir, readFile, writeFile} from 'node:fs/promises';
import {join, resolve} from 'node:path';

const session = (id, parent_thread_id) => ({type: 'session_meta', payload: {id, parent_thread_id, cwd: '/demo/build'}});
const item = payload => ({type: 'response_item', payload});
const lines = rows => rows.map(row => JSON.stringify(row) + '\n').join('');
const run = (call_id, exit_code) => [
  item({type: 'function_call', name: 'exec_command', call_id, arguments: JSON.stringify({cmd: 'go test ./private-input'})}),
  item({type: 'function_call_output', call_id, output: JSON.stringify({exit_code, output: 'PRIVATE_OUTPUT includes the word failure'})}),
];

const test = base.extend({
  dashboard: async ({page}, use, info) => {
    const root = info.outputPath('sessions');
    await mkdir(root, {recursive: true});
    let server;
    try {
      await use(async (files, {agent = 'codex', content = false} = {}) => {
        for (const [name, data] of Object.entries(files)) await writeFile(join(root, name), data);
        const args = ['serve', '--agent', agent, '--dir', root, '--poll', '100ms', '--listen', '127.0.0.1:0'];
        if (content) args.push('--include-content');
        server = spawn(resolve('bin/agentview'), args, {stdio: ['ignore', 'pipe', 'pipe']});
        server.stderr.resume();
        const [banner] = await once(server.stdout, 'data');
        const url = String(banner).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-zA-Z0-9]+/)[0];
        await page.goto(url);
        await page.locator('#tour-skip').click();
        await page.locator('#window').selectOption('all');
        return root;
      });
    } finally {
      if (server?.pid && server.exitCode === null && server.signalCode === null) {
        const exited = once(server, 'exit');
        server.kill('SIGTERM');
        await exited;
      }
    }
  },
});

test('a live child failure opens the affected source beyond page one without exposing content', async ({dashboard, page}) => {
  await page.setViewportSize({width: 800, height: 850});
  const root = await dashboard({
    'rollout-main.jsonl': lines([session('main')]),
    'rollout-child.jsonl': lines([session('child', 'main'),
      ...Array.from({length: 220}, (_, i) => item({type: 'message', role: 'assistant', content: 'Progress ' + i}))]),
    'rollout-quiet.jsonl': lines([session('quiet-pass'), ...run('ok', 0)]),
  });
  await expect(page.locator('#inventory-note')).toContainText('2 conversations from 3 sources');
  const count = page.locator('#attention-count');
  const dialog = page.locator('#attention-dialog');
  await expect(count).toHaveText('0');
  await appendFile(join(root, 'rollout-child.jsonl'), lines(run('late-check', 2)));
  await expect(count).toHaveText('1');

  await page.locator('#search').fill('quiet-pass');
  await expect(count).toHaveText('0');
  await page.locator('#attention-open').click();
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('.attention-group')).toHaveCount(0);
  await page.locator('#attention-close').click();

  await page.locator('#search').fill('');
  await page.locator('#theme-select').selectOption('dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.locator('#attention-open').click();
  await expect(dialog.locator('.attention-group')).toHaveCount(1);
  await expect(dialog.locator('.attention-source')).toHaveCount(1);
  await expect(dialog).not.toContainText(/private-input|PRIVATE_OUTPUT/);
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);

  const read = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === '/api/history' && url.searchParams.get('kind') === 'recorded-failures';
  });
  await dialog.getByRole('button', {name: /View failures/i}).click();
  const response = await read;
  expect(response.ok()).toBe(true);
  expect(await response.text()).not.toMatch(/private-input|PRIVATE_OUTPUT/);
  await expect(dialog).toBeHidden();
  await expect(page.locator('#detail-id')).toHaveText('child');
  const result = page.locator('#timeline details.tool-result');
  await expect(result).toHaveCount(1);
  expect(await result.evaluate(el => el.dataset.callID)).toBe('late-check');
  await expect(page.locator('#event-type')).toHaveValue('recorded-failures');
  const repeated = page.waitForRequest(request => new URL(request.url()).pathname === '/api/history');
  await page.locator('#search-session').click();
  expect(new URL((await repeated).url()).searchParams.get('kind')).toBe('recorded-failures');
  await expect(result).toContainText('failure · exit 2');
  await expect(result).toContainText('Payload hidden');
  await expect(page.locator('#timeline')).not.toContainText(/private-input|PRIVATE_OUTPUT/);
});

test('content mode pairs a recorded failure with its input and omits successful results', async ({dashboard, page}) => {
  await dashboard({'rollout-build.jsonl': lines([session('build'), ...run('pass', 0), ...run('fail', 2)])}, {content: true});
  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#attention-open').click();
  await page.locator('#attention-dialog .attention-view').click();
  const result = page.locator('#timeline details.tool-result');
  await expect(result).toHaveCount(1);
  expect(await result.evaluate(el => el.dataset.callID)).toBe('fail');
  await result.locator(':scope > summary').click();
  await expect(result.locator(':scope > pre')).toContainText('PRIVATE_OUTPUT');
  await result.locator('.paired-request > summary').click();
  await expect(result.locator('.paired-request > pre')).toContainText('go test ./private-input');
});

test('Rovo filters the saved window locally instead of submitting an unsupported history query', async ({dashboard, page}) => {
  const snapshot = {id: 'rovo-build', message_history: [
    ...Array.from({length: 125}, () => ({kind: 'response', parts: [{part_kind: 'text', content: 'Progress'}]})),
    {kind: 'request', parts: [{part_kind: 'tool-return', tool_name: 'bash', tool_call_id: 'denied',
      content: 'PRIVATE_OUTPUT', outcome: 'denied'}]},
  ]};
  await dashboard({'session_context.json': JSON.stringify(snapshot)}, {agent: 'rovo'});
  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#attention-open').click();
  const filters = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history' && url.searchParams.has('kind')) filters.push(url.searchParams.get('kind'));
  });
  await page.locator('#attention-dialog .attention-view').click();
  await expect(page.locator('#event-type')).toHaveValue('failures');
  await expect(page.locator('#view-note')).toContainText('Saved snapshot window');
  await expect(page.locator('#timeline details.tool-result')).toContainText('native denied');
  await expect(page.locator('#timeline .assistant')).toHaveCount(0);
  expect(filters.filter(kind => kind !== 'all')).toEqual([]);
});

test('Copilot counts child failures once and keeps checkpoint replays out when switching participants', async ({dashboard, page}, info) => {
  const fixture = await readFile('testdata/copilot-interleaved.synthetic.jsonl', 'utf8');
  const replay = {type: 'tool.execution_complete', agentId: 'child-1', checkpoint: true,
    data: {toolCallId: 'replayed', success: false, error: {message: 'CHECKPOINT_FAILURE'}}};
  await mkdir(info.outputPath('sessions', 'copilot-interleaved'), {recursive: true});
  await dashboard({'copilot-interleaved/events.jsonl': fixture.trimEnd() + '\n' + lines([replay])}, {agent: 'copilot'});

  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#attention-open').click();
  const source = page.locator('#attention-dialog .attention-source');
  await expect(source).toContainText('Copilot session');
  await expect(source).not.toContainText('Main agent');
  await source.locator('.attention-view').click();
  const results = page.locator('#timeline details.tool-result');
  await expect(results).toHaveCount(1);
  expect(await results.evaluate(el => el.dataset.callID)).toBe('same');
  await expect(page.locator('#event-type')).toHaveValue('recorded-failures');

  const laneRead = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === '/api/history' && url.searchParams.has('participant');
  });
  await page.locator('#agent-family').getByRole('button', {name: 'Agent · child-1'}).click();
  const history = await (await laneRead).json();
  expect(history.query.kind).toBe('recorded-failures');
  expect(history.events.map(event => event.call_id)).toEqual(['same']);
  await expect(results).toHaveCount(1);
  expect(await results.evaluate(el => el.dataset.callID)).toBe('same');

  // The ordinary filter can still inspect both records on demand.
  await page.locator('#event-type').selectOption('failures');
  await page.locator('#search-session').click();
  await expect(results).toHaveCount(2);
  await expect(page.locator('#timeline')).toContainText('Checkpoint replay');
});

test('reviewing a source survives polls, allows undo and reopens on a new failure', async ({dashboard, page}) => {
  const file = 'rollout-review.jsonl';
  const root = await dashboard({[file]: lines([session('review'), ...run('first', 2)])});
  const count = page.locator('#attention-count');
  const mark = page.getByRole('button', {name:'Mark reviewed', exact:true});
  await expect(count).toHaveText('1');
  await page.locator('#attention-open').click();
  await mark.click();
  await expect(count).toHaveText('0');
  await page.locator('#attention-reviewed').click();
  await expect(page.locator('.attention-source')).toHaveCount(1);
  await page.getByRole('button', {name:'Undo review'}).click();
  await expect(count).toHaveText('1');
  await page.locator('#attention-pending').click();
  await mark.click();
  const path = join(root, file);
  await appendFile(path, lines(run('successful-retry', 0)));
  await expect(page.locator('#metric-strip')).toContainText(/Tool calls\s*2/i);
  await expect(count).toHaveText('0');
  await appendFile(path, lines(run('second', 2)));
  await expect(count).toHaveText('1');
  await expect(page.locator('.attention-source')).toContainText('2 records');
  await mark.click();
  await expect(count).toHaveText('0');
  await page.reload();
  await expect(count).toHaveText('1');
});

test('a disconnected queue hides stale actions and restores the current inventory on reconnect', async ({dashboard, page}) => {
  await dashboard({'rollout-offline.jsonl':lines([session('offline'), ...run('check', 1)])});
  const count = page.locator('#attention-count');
  await expect(count).toHaveText('1');
  await page.locator('#attention-open').click();
  await page.route('**/api/sessions', route => route.abort());
  await expect(page.locator('#attention-list')).toContainText('disconnected');
  await expect(page.locator('.attention-view')).toHaveCount(0);
  await expect(page.locator('.attention-mark')).toHaveCount(0);
  await page.unroute('**/api/sessions');
  await expect(page.locator('.attention-view')).toBeEnabled();
  await expect(count).toHaveText('1');
});

test('triage filters recorded counts, keeps focus across polls and restores reviewed evidence', async ({dashboard, page}) => {
  const root = await dashboard({
    'rollout-many.jsonl':lines([session('many'), ...run('a', 1), ...run('b', 2), ...run('c', 1)]),
    'rollout-once.jsonl':lines([session('once'), ...run('d', 1)]),
  });
  await page.locator('#theme-select').selectOption('dark');
  await page.locator('#attention-open').click();
  const dialog = page.locator('#attention-dialog');
  await expect(dialog.locator('.attention-source')).toHaveCount(2);
  await page.locator('#attention-frequency').selectOption('repeated');
  await expect(dialog.locator('.attention-source')).toHaveCount(1);
  await expect(dialog.locator('.attention-reason')).toContainText('3 recorded failures');
  await expect(dialog.locator('.attention-reason')).toContainText('may be unrelated');
  await page.locator('#attention-kind').selectOption('api.error');
  await expect(dialog.locator('.attention-source')).toHaveCount(0);
  await expect(dialog.locator('.attention-empty')).toContainText('triage filters');
  await page.locator('#attention-kind').selectOption('tool.result');
  await page.locator('#attention-order').selectOption('records');
  const view = dialog.locator('.attention-view');
  await view.focus();
  await appendFile(join(root, 'rollout-many.jsonl'), lines(run('another-failure', 2)));
  await expect(dialog.locator('.attention-reason')).toContainText('4 recorded failures');
  await expect(view).toBeFocused();
  await expect(dialog).not.toContainText(/private-input|PRIVATE_OUTPUT/);
  await dialog.locator('.attention-mark').click();
  await expect(dialog.locator('.attention-source')).toHaveCount(0);
  await page.locator('#attention-reviewed').click();
  await expect(dialog.locator('.attention-source')).toHaveCount(1);
  await dialog.getByRole('button', {name:'Undo review'}).click();
  await page.locator('#attention-pending').click();
  await expect(dialog.locator('.attention-source')).toHaveCount(1);
  await page.setViewportSize({width:375, height:812});
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
});
