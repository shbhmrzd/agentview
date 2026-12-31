import {test as base, expect} from '@playwright/test';
import {once} from 'node:events';
import {spawn} from 'node:child_process';
import {join, resolve} from 'node:path';
import {mkdir, writeFile, appendFile} from 'node:fs/promises';

const item = payload => ({type:'response_item', payload});
const message = content => item({type:'message', role:'assistant', content});
const request = (id, cmd = 'go test ./...') => item({
  type:'function_call', call_id:id, name:'exec_command', arguments:JSON.stringify({cmd}),
});
const result = (id, exit_code, output) => item({
  type:'function_call_output', call_id:id, output:JSON.stringify({exit_code, output}),
});

const test = base.extend({
  includeContent:[true, {option:true}],
  workspace:async ({page, includeContent}, use, testInfo) => {
    const dir = testInfo.outputPath('fixture');
    await mkdir(dir, {recursive:true});
    const path = join(dir, 'rollout-build.jsonl');
    const rows = [
      {type:'session_meta', payload:{id:'demo-build',cwd:'/demo/retry'}},
      request('a'), result('a',1,'<b>test failed</b>'), message('Checking the input file.'),
      ...Array.from({length:205}, (_,i) => message('Progress ' + i)),
      {type:'compacted',payload:{message:'Recorded context change'}}, message('Checking the fix.'),
      request('b'), result('b',0,'ok'), message('All tests passed.'),
      request('c','go test -count=2 ./...'), {type:'future-event'},
    ];
    await writeFile(path, rows.map(row => JSON.stringify(row)).join('\n') + '\n');
    const args = ['serve','--agent','codex','--dir',dir,'--listen','127.0.0.1:0','--poll','100ms'];
    if (includeContent) args.push('--include-content');
    const server = spawn(resolve('bin/agentview'),args,{stdio:['ignore','pipe','pipe']});
    server.stderr.resume();
    try {
      const [line] = await once(server.stdout,'data');
      const url = String(line).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0];
      await page.goto(url);
      await page.locator('#tour-skip').click();
      await page.locator('#window').selectOption('all');
      await page.locator('#session-list button').first().click();
      await expect(page.locator('#timeline .tool')).not.toHaveCount(0);
      const open = page.getByRole('button',{name:'Repeated work',exact:true});
      const dialog = page.getByRole('dialog',{name:'Repeated work'});
      await use({page, open, dialog, path});
    } finally {
      if (server.pid && server.exitCode === null && server.signalCode === null) {
        const done = once(server,'exit');
        server.kill('SIGTERM');
        await done;
      }
    }
  },
});

test('unfiltered read crosses pages and preserves filters while inspecting exact evidence', async ({workspace}) => {
  const {page, open, dialog} = workspace;
  await page.locator('#event-type').selectOption('failures');
  await page.locator('#trace-search').fill('narrow view');
  const requests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history') requests.push([...url.searchParams.keys()]);
  });
  await open.click();
  await expect(dialog).toContainText('exec_command × 2');
  expect(requests).toEqual([['id','usage'],['id','cursor']]);
  await expect(dialog).toContainText('1 source diagnostic omitted');
  const record = dialog.locator('article');
  await expect(record).toContainText('go test ./...');
  await dialog.getByRole('button',{name:/^Result ·/}).click();
  await expect(record).toContainText('failure · exit 1');
  await expect(dialog.getByRole('button',{name:/^Result ·/})).toHaveAttribute('aria-pressed','true');
  await expect(record).toContainText('<b>test failed</b>');
  await expect(record.locator('b')).toHaveCount(0);
  await record.getByText('Record provenance').click();
  await expect(record).toContainText('Call ID: a');
  await dialog.getByRole('button',{name:/^Following reply/}).click();
  await expect(record).toContainText('Checking the input file.');
  await dialog.getByLabel('Occurrence').selectOption('1');
  await expect(dialog).toContainText('Possible retry ·');
  await dialog.getByRole('button',{name:/^Result ·/}).click();
  await expect(record).toContainText('success · exit 0');
  await dialog.getByLabel('Intervening events').selectOption('2');
  await expect(record).toContainText('Checking the input file.');
  await dialog.getByRole('button',{name:/Compaction ·/}).click();
  await expect(record).toContainText('context.compacted');
  await record.getByRole('button',{name:/Next event/}).click();
  await expect(record).toContainText('Checking the fix.');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(page.locator('#trace-search')).toHaveValue('narrow view');
  await expect(page.locator('#event-type')).toHaveValue('failures');
});

test('a hidden owner change on a later page discards earlier findings', async ({workspace}) => {
  const {open,dialog,path} = workspace;
  await open.click();
  await expect(dialog).toContainText('exec_command × 2');
  await appendFile(path,JSON.stringify({type:'session_meta',payload:{id:'other-owner'}}) + '\n');
  await dialog.getByRole('button',{name:'Reload findings'}).click();
  await expect(dialog).toContainText('missing or conflicting session or agent identities');
  await expect(dialog).not.toContainText('go test');
  await expect(dialog.locator('.wf-layout')).toHaveCount(0);
});

test('reload catches a late duplicate and removes the old result link', async ({workspace}) => {
  const {open, dialog, path} = workspace;
  await open.click();
  await expect(dialog.getByRole('button',{name:/^Result ·/})).toBeVisible();
  await appendFile(path, JSON.stringify(result('a',0,'second result')) + '\n');
  await expect(dialog).toContainText('New activity observed.');
  await dialog.getByRole('button',{name:'Reload findings'}).click();
  await expect(dialog).toContainText('Reused call ID');
  await expect(dialog.getByRole('button',{name:/^Result ·/})).toHaveCount(0);
});

test('cancelled reads cannot replace a later warning about the wrong source', async ({workspace}) => {
  const {page, open, dialog} = workspace;
  let release;
  const wait = new Promise(resolve => { release = resolve; });
  let first = true;
  await page.route('**/api/history?*', async route => {
    if (first) {
      first = false;
      await wait;
      await route.abort().catch(() => {});
      return;
    }
    const response = await route.fetch();
    const page = await response.json();
    page.source.path = '/other/source';
    await route.fulfill({json:page});
  });
  const started = page.waitForRequest('**/api/history?*');
  await open.click();
  await started;
  await dialog.getByRole('button',{name:'Cancel read'}).click();
  await expect(dialog).toContainText('Read cancelled.');
  await dialog.getByRole('button',{name:'Reload findings'}).click();
  await expect(dialog).toContainText('Could not verify');
  release();
  await expect(dialog).not.toContainText('go test');
});

test('empty pages count toward the read limit and never imply complete coverage', async ({workspace}) => {
  const {open, page, dialog} = workspace;
  let pages = 0, history;
  await page.route('**/api/history?*', async route => {
    history ??= await (await route.fetch()).json();
    pages++;
    await route.fulfill({json:{...history, events:[], page:pages, next_cursor:'page-' + (pages+1)}});
  });
  await open.click();
  await expect(dialog).toContainText('Read limit reached');
  expect(pages).toBe(25);
});

test.describe('metadata only', () => {
  test.use({includeContent:false});
  test('markers and provenance remain accessible without exposing inputs', async ({workspace}) => {
    const {page, open, dialog} = workspace;
    await page.locator('#theme-select').selectOption('dark');
    await open.click();
    await expect(dialog).toContainText('Exact request matching needs --include-content');
    await expect(dialog).toContainText('Repeated requests · Unavailable');
    await expect(dialog).toContainText('context.compacted');
    await expect(dialog).not.toContainText('go test');
    await page.setViewportSize({width:390,height:844});
    await expect.poll(() => dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
    await dialog.getByRole('button',{name:/Next event/}).click();
    await expect(dialog).toContainText('Content hidden.');
    await expect(dialog).not.toContainText('Checking the fix.');
    await dialog.getByRole('button',{name:'Close'}).click();
    await expect(open).toBeFocused();
  });
});
