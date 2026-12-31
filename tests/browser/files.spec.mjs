import {appendFile, readFile} from 'node:fs/promises';
import {join} from 'node:path';
import {expect, lines, test} from './verification-server.mjs';

const session = id => ({type:'session_meta', payload:{id, cwd:`/demo/${id}`}});
const item = payload => ({type:'response_item', payload});
const edit = (call_id, patch) => item({type:'custom_tool_call', name:'apply_patch', call_id,
  input:`*** Begin Patch\n${patch}\n*** End Patch\n`});
const result = (call_id, exit_code) => item({type:'custom_tool_call_output', call_id,
  output:JSON.stringify({exit_code,output:exit_code ? 'Rejected patch' : 'Updated file'})});
const name = 'rollout-checkout.jsonl';
const patch = edit('first', '*** Update File: src/cart.ts\n@@\n-return 0\n+return price\n*** Add File: tests/cart.ts\n+test("price")');

test('Files & Diffs follows edits across pages, preserving failed attempts and the History filter', async ({page, dashboard}) => {
  const dir = await dashboard({[name]:[session('shop'), patch, result('first',0),
    ...Array.from({length:210}, (_,i) => item({type:'message',role:'assistant',content:'Progress ' + i})),
    edit('retry','*** Update File: src/cart.ts\n@@\n-return price\n+return total'), result('retry',1)]});
  await expect(page.locator('#timeline')).toContainText('Progress');
  await page.locator('#trace-search').fill('Progress');
  await page.locator('#files-tab').click();
  const pane = page.locator('#files-view');
  await expect(pane.locator('.file-row')).toHaveCount(2);
  await pane.getByLabel('Filter file paths').fill('src/');
  await expect(pane.locator('.file-add').first()).toHaveText('+return price');
  await expect(pane.locator('.file-remove').first()).toHaveText('-return 0');
  await expect(pane.locator('.file-change-heading')).toHaveText(['UpdateTool succeeded','UpdateTool failed']);
  await pane.locator('.file-evidence > summary').last().click();
  await expect(pane).toContainText('Rejected patch');
  await expect(pane.locator('.file-evidence').last().locator('.provenance')).toHaveCount(2);
  await appendFile(join(dir,name), lines([edit('pending','*** Delete File: tmp.ts')]));
  await page.locator('#refresh-history').click();
  await expect(pane.locator('.file-row')).toHaveCount(3);
  await expect(pane).toContainText('1 unconfirmed');
  await page.locator('#history-tab').click();
  await expect(page.locator('#trace-search')).toHaveValue('Progress');
  await expect(pane).toBeEmpty();
});

test('Claude Write is not an inferred addition; Edit text stays inert on narrow screens', async ({page, dashboard}) => {
  const use = (id,name,input) => ({type:'assistant',sessionId:'claude-shop',message:{role:'assistant',content:[
    {type:'tool_use',id,name,input}]}});
  const file_path = 'src/' + 'cart'.repeat(30) + '.ts';
  await dashboard({'claude.jsonl':[
    use('write','Write',{file_path,content:'+<img src="not-a-request">'}),
    {type:'user',sessionId:'claude-shop',message:{role:'user',content:[
      {type:'tool_result',tool_use_id:'write',is_error:false,content:'Saved'}]}},
    use('edit','Edit',{file_path,old_string:'a',new_string:'b',replace_all:true})
  ]},true,'claude');
  await page.setViewportSize({width:390,height:810});
  await page.locator('#theme-select').selectOption('dark');
  await page.locator('#files-tab').click();
  const pane = page.locator('#files-view');
  await expect(pane).toContainText('Tool succeeded');
  await expect(pane).toContainText('Unconfirmed');
  await expect(pane).toContainText('Replace all');
  await expect(pane.locator('.file-patch').first()).toHaveText('+<img src="not-a-request">');
  await expect(pane.locator('img')).toHaveCount(0);
  await expect(pane.locator('.file-add')).toHaveText('+b');
  expect(await pane.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
});

test('metadata mode does not fetch file evidence or expose edit paths', async ({page,dashboard}) => {
  await dashboard({[name]:[session('private'),patch,result('first',0)]},false);
  await expect(page.locator('#timeline details.tool-result')).toHaveCount(1);
  const reads = [];
  page.on('request', req => { if (/\/api\/(history|reveal)/.test(req.url())) reads.push(req.url()); });
  await page.locator('#files-tab').click();
  await expect(page.locator('#files-view')).toContainText('--include-content');
  await expect(page.locator('body')).not.toContainText('src/cart.ts');
  expect(reads).toEqual([]);
});

test('kept tabs restore the view but neither saved state nor redacted exports include edits', async ({page,dashboard}) => {
  await dashboard({[name]:[session('shop'),patch,result('first',0)]});
  await page.locator('#files-tab').click();
  await page.getByLabel('Filter file paths').fill('src/cart.ts');
  await expect(page.locator('.file-add')).toContainText('return price');
  await page.locator('#keep').click();
  const saved = await page.evaluate(() => sessionStorage.getItem('agentview.tabs.v1'));
  expect(JSON.parse(saved).tabs[0].mode).toBe('files');
  const pending = page.waitForEvent('download');
  await page.locator('#export-investigation').click();
  const exported = await readFile(await (await pending).path(), 'utf8');
  expect(saved + exported).not.toMatch(/src\/cart\.ts|return price|tests\/cart\.ts/);
  await page.reload();
  await expect(page.locator('#files-tab')).toHaveAttribute('aria-pressed','true');
  await expect(page.locator('.file-row')).toHaveCount(2);
  await expect(page.getByLabel('Filter file paths')).toHaveValue('');
});

test('changing sessions revokes the pending read and never shows stale file paths', async ({page,dashboard}) => {
  await dashboard({[name]:[session('shop'),patch], 'rollout-other.jsonl':[session('other'),
    edit('other','*** Delete File: other.txt')]});
  await page.locator('#session-list [data-session]').filter({hasText:'shop'}).click();
  await expect(page.locator('#timeline')).toContainText('src/cart.ts');
  const pending = Promise.withResolvers();
  await page.route('**/api/history?*', route => pending.resolve(route), {times:1});
  await page.locator('#files-tab').click();
  const route = await pending.promise;
  await page.locator('#session-list [data-session]').filter({hasText:'other'}).click();
  await route.continue();
  await page.locator('#files-tab').click();
  await expect(page.locator('#files-view')).toContainText('other.txt');
  await expect(page.locator('#files-view')).not.toContainText('src/cart.ts');
});
