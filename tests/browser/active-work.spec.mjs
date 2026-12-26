import {test as base,expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {appendFile, mkdir, writeFile} from 'node:fs/promises';
import {join, resolve} from 'node:path';

const session = (id, parent_thread_id) => ({type:'session_meta',payload:{id,parent_thread_id,cwd:'/private/work/checkout'}});
const item = payload => ({type:'response_item',payload});
const event = item({type:'message',role:'assistant',content:'HIDDEN_MESSAGE'});
const lines = records => records.map(record => JSON.stringify(record)+'\n').join('');
const test = base.extend({
  home:async ({page},use,info)=>{
    const home = info.outputPath('profile'), codex = join(home,'codex'), dir = join(codex,'sessions');
    const claude = join(home,'claude');
    await mkdir(dir,{recursive:true});
    await mkdir(join(claude,'projects'),{recursive:true});
    const child = join(dir,'rollout-review.jsonl');
    await writeFile(join(dir,'rollout-main.jsonl'),lines([session('main-task')]));
    await writeFile(child,lines([session('review','main-task'),
      item({type:'function_call',name:'exec_command',call_id:'test-1',arguments:'{"cmd":"PRIVATE_INPUT"}'}),
      item({type:'function_call_output',call_id:'test-1',output:'{"exit_code":1,"output":"PRIVATE_OUTPUT"}'})]));
    await writeFile(join(claude,'projects','task.jsonl'),lines([
      {type:'assistant',sessionId:'frontend',cwd:'/private/work/site',message:{role:'assistant',content:[{type:'text',text:'PRIVATE_TEXT'}]}}
    ]));
    const server = spawn(resolve('bin/agentview'),['serve','--listen','127.0.0.1:0','--poll','100ms'],{
      env:{...process.env,HOME:home,CODEX_HOME:codex,CLAUDE_CONFIG_DIR:claude},stdio:['ignore','pipe','pipe']});
    server.stderr.resume();
    try {
      const [line] = await once(server.stdout,'data');
      const url = String(line).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0];
      await use({url,child});
    } finally {
      if (server.pid && server.exitCode===null && !server.signalCode) {
        const exit=once(server,'exit'); server.kill('SIGTERM'); await exit;
      }
    }
  }
});
async function start(page, home) {
  await page.goto(home.url);
  await page.locator('#tour-skip').click();
  await expect(page.locator('#active-work')).toBeVisible();
  await expect(page.locator('.aw-card')).toHaveCount(2);
  await expect(page.locator('.aw-attention strong')).toHaveText('1');
}
test('home observes a child across polls and opens its exact source without prefetching history',async ({page,home})=>{
  const reads=[];
  page.on('request',r=>{if (/\/api\/(history|session\?|reveal|live)/.test(r.url())) reads.push(r.url().split('?')[0]);});
  await start(page, home);
  await expect(page.locator('.aw-stat strong').first()).toHaveText('0');
  await appendFile(home.child,lines([event]));
  await expect(page.locator('.aw-stat strong').first()).toHaveText('1');
  await expect(page.locator('.aw-card')).toHaveCount(1);
  await expect(page.locator('.aw-latest')).toContainText('review');
  await expect(page.locator('.aw-failures')).toHaveText('View 1 recorded failure');
  await page.locator('.aw-family summary').click();
  const child=page.locator('.aw-source').filter({hasText:'review'}).locator('button');
  await child.focus();
  await appendFile(home.child,lines([event]));
  await page.waitForResponse(r=>r.url().endsWith('/api/sessions'));
  await expect(child).toBeFocused();
  await expect(page.locator('#active-work')).not.toContainText(/PRIVATE_|HIDDEN_MESSAGE|\/private\/work/);
  expect(reads).toEqual([]);
  await child.click();
  await expect(page.locator('#detail-id')).toHaveText('review');
  await expect(page.locator('#history-tab')).toBeFocused();
  await expect(page.locator('#reveal-dialog')).toBeHidden();
  await page.locator('#active-nav').click();
  await expect(page.locator('.aw-family')).toHaveAttribute('open','');
  await page.locator('.aw-failures').click();
  await expect(page.locator('#detail-id')).toHaveText('review');
  await expect(page.locator('#event-type')).toHaveValue('recorded-failures');
});
test('global attention reaches a filtered-out child and shares review state with the list',async ({page,home})=>{
  await start(page,home);
  await page.locator('[data-provider="claude"]').click();
  await page.locator('#search').fill('frontend');
  await expect(page.locator('#attention-count')).toHaveText('0');
  await page.locator('#active-nav').click();
  await page.locator('.aw-attention').click();
  await expect(page.locator('#attention-scope')).toContainText('All providers');
  await page.locator('.attention-view').click();
  await expect(page.locator('#detail-id')).toHaveText('review');
  await expect(page.locator('#event-type')).toHaveValue('recorded-failures');
  await expect(page.locator('#search')).toHaveValue('');
  await page.locator('#attention-open').click();
  await page.locator('.attention-mark').click();
  await page.locator('#attention-close').click();
  await page.locator('#active-nav').click();
  await expect(page.locator('.aw-attention strong')).toHaveText('0');
  await page.locator('.aw-attention').click();
  await page.locator('#attention-reviewed').click();
  await page.locator('.attention-mark').click();
  await page.locator('#attention-close').click();
  await expect(page.locator('.aw-attention strong')).toHaveText('1');
});
test('explicit session links take precedence over the default overview',async ({page,home})=>{
  await page.addInitScript(()=>{window.agentViewSession={agent:'codex',id:'review'};});
  await page.route('**/api/sessions',async route=>{
    const response=await route.fetch(),json=await response.json();
    if (!json.sessions.some(s=>s.session_id==='review')) json.desktop_indexing={codex:true};
    await route.fulfill({response,json});
  });
  await page.goto(home.url);
  await expect(page.locator('#detail-id')).toHaveText('review');
  await expect(page.locator('#active-work')).toBeHidden();
  await expect(page.locator('#tour-dialog')).toBeHidden();
});
test('overview stays usable on narrow and wide screens and kept tabs reopen the investigation',async ({page,home})=>{
  await start(page,home);
  for (const width of [390,1024,1440]) {
    await page.setViewportSize({width,height:880});
    await page.locator('#theme-select').selectOption(width===390?'dark':'light');
    await expect(page.locator('.aw-attention')).toBeVisible();
    expect(await page.locator('#active-work').evaluate(n=>n.scrollWidth<=n.clientWidth+1)).toBe(true);
    if (process.env.AGENTVIEW_PREVIEW) await page.screenshot({path:'test-results/home-'+width+'.png'});
  }
  await page.locator('.aw-browse').first().click();
  await expect(page.locator('#search')).toBeFocused();
  await page.locator('#keep').click();
  const id=await page.locator('#detail-id').textContent();
  await page.reload();
  await expect(page.locator('#active-work')).toBeHidden();
  await expect(page.locator('#detail-id')).toHaveText(id);
});
