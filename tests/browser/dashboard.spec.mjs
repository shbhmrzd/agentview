import {test, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {mkdtemp, writeFile, readFile, appendFile, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

let child, root, url;
const responseItem = payload => JSON.stringify({type: 'response_item', payload}) + '\n';
const message = (content, role = 'assistant') => responseItem({type: 'message', role, content});
test.beforeAll(async () => {
  root=await mkdtemp(join(tmpdir(),'agentview-browser-'));
  await writeFile(join(root,'rollout-parent.jsonl'),await readFile('testdata/native-shapes/codex.jsonl'));
  await writeFile(join(root,'rollout-child.jsonl'),JSON.stringify({type:'session_meta',payload:{id:'fixture-child',parent_thread_id:'fixture-parent',agent_path:'/root/review',cwd:'/demo/project'}})+'\n'+message('Child investigation result'));
  await writeFile(join(root,'rollout-long.jsonl'),JSON.stringify({type:'session_meta',payload:{id:'long-history',cwd:'/demo/long-history'}})+'\n'+Array.from({length:410},(_,i)=>message(`History marker ${i}`)).join(''));
  child=spawn(resolve('bin/agentview'),['serve','--agent','codex','--dir',root,'--include-content','--poll','100ms','--listen','127.0.0.1:0'],{stdio:['ignore','pipe','pipe']});
  url=await new Promise((resolve,reject)=>{
    let output='';const timer=setTimeout(()=>reject(new Error('Server startup timeout: '+output)),10000);
    child.on('error',error=>{clearTimeout(timer);reject(error);});
    child.on('exit',code=>{clearTimeout(timer);reject(new Error(`Server exit ${code}: ${output}`));});
    child.stderr.on('data',data=>{output+=data;});
    child.stdout.on('data',data=>{output+=data;const match=output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);if(match){clearTimeout(timer);resolve(match[0]);}});
  });
});
test.afterAll(async()=>{
  if(child && child.exitCode===null){await new Promise(resolve=>{child.once('exit',resolve);child.kill('SIGTERM');});}
  if(root)await rm(root,{recursive:true,force:true});
});
async function open(page) {
  await page.goto(url);
  await expect(page.locator('#tour-dialog')).toBeVisible();
  await page.locator('#tour-skip').click();
  await expect(page.locator('#connection')).toContainText('Connected');
  await page.locator('#window').selectOption('all');
}
async function select(page,text) {await page.locator('#search').fill(text);await page.locator('#session-list button').first().click();}

test('failure payload, paired request, agent tree, tour and theme are usable',async({page})=>{
  const errors=[];page.on('pageerror',error=>errors.push(error.message));
  await open(page);await select(page,'PRIVATE_FIXTURE');
  await expect(page.locator('#metric-strip')).toContainText('Failure evidence');
  await page.locator('#history-tab').click();
  await page.locator('#event-type').selectOption('failures');
  const result=page.locator('#timeline details.tool').first();await result.locator(':scope > summary').click();
  await expect(result.locator(':scope > .outcome')).toContainText('Outcome: failure · exit 2');
  await result.getByText('Matched input payload',{exact:true}).click();
  await expect(result.locator('.paired-request')).toContainText('exit 2');
  await page.locator('#agents-tab').click();
  await expect(page.locator('.agent-tree')).toContainText('fixture-child');
  const reviewer=page.locator('.tree-node').last();
  await expect(reviewer.locator(':scope > summary .tree-evidence')).toContainText('Spawn linked');
  await reviewer.locator(':scope > summary').click();
  const link=reviewer.locator(':scope > .tree-body > details.tree-delegation');
  await expect(link.locator(':scope > summary')).toContainText('Recorded spawn request & result');
  await link.locator(':scope > summary').click();
  await expect(link.locator('.paired-request > pre')).toBeVisible();
  await expect(link.locator('.paired-request > pre')).toContainText('Inspect the failing command');
  await expect(link.locator('.spawn-receipt')).toContainText('/root/review');
  await expect(link.getByRole('button',{name:'Open linked child →'})).toBeVisible();
  await link.getByRole('button',{name:'Open linked child →'}).click();
  await expect(page.locator('#detail-id')).toHaveText('fixture-child');
  await page.locator('#theme-select').selectOption('dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
  await page.locator('#take-tour').click();await expect(page.locator('#tour-dialog')).toBeVisible();
  await page.locator('#tour-payload-shortcut').click();await expect(page.locator('#tour-payload-demo')).toBeVisible();
  await page.getByRole('button', {name: 'Back', exact: true}).click();
  await expect(page.locator('#tour-description')).toContainText('press Enter to search every page');
  await expect(page.locator('#tour-description')).toContainText('Conversation outline');
  await expect(page.locator('#tour-description')).toContainText('Open result');
  expect(errors).toEqual([]);
});

test('history pages reach the final record and live appends arrive',async({page})=>{
  await open(page);await select(page,'long-history');
  await expect(page.locator('#timeline')).toContainText('History marker 0');
  await page.locator('#next-history').focus();await page.keyboard.press('Enter');await expect(page.locator('#view-note')).toContainText('page 2');
  await expect(page.locator('#next-history')).toBeFocused();
  await page.locator('#next-history').click();await expect(page.locator('#timeline')).toContainText('History marker 409');
  await expect(page.locator('#next-history')).toHaveCount(0);
  await expect(page.locator('#previous-history')).toBeFocused();
  await page.getByRole('button',{name:'Previous page'}).click();await expect(page.locator('#view-note')).toContainText('page 2');
  await page.getByRole('button',{name:'Next page',exact:true}).click();await expect(page.locator('#view-note')).toContainText('page 3');
  await page.locator('#live-tab').click();
  await appendFile(join(root,'rollout-long.jsonl'),message('LIVE_BROWSER_CANARY'));
  await expect(page.locator('#timeline')).toContainText('LIVE_BROWSER_CANARY');
  await expect(page.locator('#timeline')).toContainText('Time unknown');
});

test('Enter searches beyond the current history page and keeps the query visible', async ({page}) => {
  await appendFile(join(root, 'rollout-long.jsonl'), message('İstanbul build failure'));
  await open(page);
  await select(page, 'long-history');
  const timeline = page.locator('#timeline');
  const match = timeline.getByText('İstanbul build failure', {exact: true});
  await expect(timeline.getByText('History marker 0', {exact: true})).toBeVisible();
  await expect(match).toHaveCount(0);

  const search = page.getByRole('searchbox', {name: 'Find in this trace'});
  // Go search matches the dotted capital İ here. Re-filtering in JS would lose the result.
  const query = 'iSTANBUL build';
  await search.fill(query);
  await search.press('Enter');
  await expect(match).toBeVisible();
  await expect(search).toHaveValue(query);
});

test('conversation outline jumps to the exact repeated prompt on a later history page', async ({page}) => {
  const repeated = 'Show me the migration status.';
  const middle = 'Review the pending changes.';
  const before = 'The migration is still pending.';
  const after = 'The migration has finished.';
  const records = [
    JSON.stringify({type:'session_meta', payload:{id:'outline-history', cwd:'/demo/migration'}}) + '\n',
    message(repeated, 'user'), message(before),
    message(middle, 'user'),
    ...Array.from({length: 220}, (_, index) => message(`Inspecting change ${index}`)),
    message(repeated, 'user'), message(after),
  ];
  await writeFile(join(root, 'rollout-outline.jsonl'), records.join(''));
  await open(page);
  await select(page, 'outline-history');

  const timeline = page.locator('#timeline');
  await expect(timeline.getByText(before, {exact: true})).toBeVisible();
  await expect(timeline.getByText(after, {exact: true})).toHaveCount(0);
  const search = page.getByRole('searchbox', {name: 'Find in this trace'});
  await search.fill(before);
  await search.press('Enter');
  await expect(page.locator('#view-note')).toContainText('Session search');

  const outline = page.locator('details').filter({has: page.getByText('Conversation outline', {exact: true})});
  await outline.locator('summary').click();
  await expect(outline.getByRole('listitem')).toHaveText([repeated, middle, repeated]);
  await outline.getByRole('button', {name: repeated, exact: true}).nth(1).click();

  await expect(timeline.getByText(after, {exact: true})).toBeVisible();
  const target = timeline.locator('article.user').filter({hasText: repeated});
  await expect(target).toBeFocused();
  await expect(target).toBeInViewport();
  await expect(search).toHaveValue('');
});

test('outline opens the failed result under the correct repeated prompt on a later history page', async ({page}) => {
  const prompt = 'Check the invoice totals.';
  const command = 'go test ./...';
  const workdir = '/demo/invoices';
  const after = 'The invoice calculation rounded down.';
  const run = (callID, exitCode, output) => [
    responseItem({type: 'function_call', name: 'exec_command', call_id: callID, arguments: JSON.stringify({cmd: command, workdir})}),
    responseItem({type: 'function_call_output', call_id: callID, output: JSON.stringify({exit_code: exitCode, output})}),
  ];
  const passed = 'PASS: the expected FAIL message was rendered.';
  const failed = 'Invoice total was 99 cents, expected 100 cents.';
  const records = [
    JSON.stringify({type: 'session_meta', payload: {id: 'outline-failures', cwd: workdir}}) + '\n',
    responseItem({type: 'unrecognized_fixture_type'}),
    message(prompt, 'user'), ...run('invoice-first', 0, passed),
    ...Array.from({length: 220}, (_, i) => message(`Reading invoice ${i}`)),
    message(prompt, 'user'), ...run('invoice-second', 1, failed),
    message(after), '{malformed}\n',
  ];
  await writeFile(join(root, 'rollout-outline-failures.jsonl'), records.join(''));
  await open(page);
  await select(page, 'outline-failures');

  const timeline = page.locator('#timeline');
  const firstResult = timeline.locator('details.tool-result').filter({hasText: passed});
  const secondResult = timeline.locator('details.tool-result').filter({hasText: failed});
  await expect(firstResult).toBeVisible();
  await expect(secondResult).toHaveCount(0);

  const outline = page.locator('#conversation-outline');
  const toggle = outline.locator(':scope > summary');
  await toggle.click();
  const groups = outline.locator('#outline-prompts > li');
  await expect(groups.getByRole('button', {name: prompt, exact: true})).toHaveCount(2);
  await expect(groups.nth(0).getByRole('list', {name: 'Recorded tool failures'})).toHaveCount(0);
  const failures = groups.nth(1).getByRole('list', {name: 'Recorded tool failures'});
  await expect(failures.getByRole('button')).toHaveCount(1);
  const openResult = failures.getByRole('button', {name: /exit 1/i});
  await expect(openResult).toHaveAccessibleName(/go test \.\/\.\.\./);
  const coverage = outline.locator('#outline-coverage');
  await expect(coverage).toContainText('1 recorded failure');
  await expect(coverage).toContainText('1 invalid record');
  await expect(coverage).toContainText('1 unsupported entry');
  await openResult.click();

  await expect(secondResult).toHaveJSProperty('open', true);
  await expect(secondResult).toBeInViewport();
  await expect(secondResult).toBeFocused();
  await expect(secondResult.locator(':scope > pre')).toContainText(failed);
  await expect(secondResult.locator(':scope > .outcome')).toContainText('Outcome: failure · exit 1');
  await expect(timeline.getByText(after, {exact: true})).toBeVisible();
  await expect(secondResult.locator('.paired-request > pre')).toBeVisible();
  await expect(secondResult.locator('.paired-request > pre')).toContainText(workdir);

  await toggle.click();
  await expect(coverage).toContainText('1 invalid record');
  await expect(coverage).toContainText('1 unsupported entry');
  await expect(failures.getByRole('button')).toHaveCount(1);
});

test('loading the next outline page preserves prompt groups and moves focus to the first new failure', async ({page}) => {
  const failedResult = callID => responseItem({type: 'function_call_output', call_id: callID, is_error: true, output: 'Command failed'});
  const records = [
    JSON.stringify({type: 'session_meta', payload: {id: 'paged-outline'}}) + '\n',
    ...Array.from({length: 200}, (_, i) => message(`Review change ${i + 1}`, 'user')),
    failedResult('before-gap'),
    responseItem({type: 'unrecognized_fixture_type'}),
    failedResult('after-gap'),
  ];
  await writeFile(join(root, 'rollout-paged-outline.jsonl'), records.join(''));
  await open(page);
  await select(page, 'paged-outline');
  const outline = page.locator('#conversation-outline');
  await outline.locator(':scope > summary').click();
  const groups = outline.locator('#outline-prompts > li');
  const coverage = outline.locator('#outline-coverage');
  await expect(groups).toHaveCount(200);
  await expect(coverage).toContainText('0 recorded failures so far');
  const more = outline.getByRole('button', {name: 'Load more'});
  await more.focus();
  await more.press('Enter');

  await expect(groups).toHaveCount(201);
  await expect(coverage).toContainText('2 recorded failures');
  await expect(coverage).toContainText('1 unsupported entry');
  await expect(coverage).toContainText('Reached end of snapshot');
  await expect(more).toBeHidden();
  const lastPrompt = groups.filter({has: page.getByRole('button', {name: 'Review change 200', exact: true})});
  const linked = lastPrompt.getByRole('button', {name: /tool reported an error.*Open result/i});
  await expect(linked).toBeFocused();
  const unlinked = groups.filter({hasText: 'No linked prompt'});
  await expect(unlinked.getByRole('button', {name: /Open result/})).toHaveCount(1);
});

test('a delayed prompt jump preserves the active Live filter', async ({page}) => {
  const prompt = 'Check migration progress.';
  await appendFile(join(root, 'rollout-long.jsonl'), message(prompt, 'user'));
  await open(page);
  await select(page, 'long-history');
  await page.getByText('Conversation outline', {exact: true}).click();

  let receiveJump;
  const paused = new Promise(resolve => { receiveJump = resolve; });
  await page.route(url => url.pathname === '/api/history' && url.searchParams.has('anchor'), async route => {
    const response = await route.fetch();
    receiveJump(() => route.fulfill({response}));
  });
  await page.getByRole('button', {name: prompt, exact: true}).click();
  const releaseJump = await paused;
  const live = page.getByRole('button', {name: /^Live activity/});
  await live.click();
  const search = page.getByRole('searchbox', {name: 'Find in this trace'});
  await search.fill('migration progress');
  await releaseJump();

  await expect(page.getByRole('button', {name: 'Cancel read'})).toBeHidden();
  await expect(live).toHaveClass(/active/);
  await expect(search).toHaveValue('migration progress');
});

test('redacted export downloads structural evidence without private text',async({page})=>{
  await open(page);await select(page,'PRIVATE_FIXTURE');
  const pending=page.waitForEvent('download');await page.locator('#export-investigation').click();
  const download=await pending;const text=await readFile(await download.path(),'utf8');
  expect(text).not.toContain('PRIVATE_FIXTURE');expect(text).not.toContain(root);
  const rows=text.trim().split('\n').map(JSON.parse);
  expect(rows.at(-1)).toMatchObject({type:'coverage',complete:true});
  expect(rows.some(row=>row.outcome?.status==='failure')).toBe(true);
  await expect(page.locator('#notice')).toContainText('Export contains structural evidence');
  for(let i=0;i<2;i++) await page.waitForResponse(r=>new URL(r.url()).pathname==='/api/sessions');
  await expect(page.locator('#notice')).toContainText('Export contains structural evidence');
});


test('failed next page preserves current events, previous navigation and retry',async({page})=>{
  await open(page);await select(page,'long-history');
  await page.locator('#next-history').click();await expect(page.locator('#view-note')).toContainText('page 2');
  const previous=await page.locator('#timeline .event-content').allTextContents();
  await page.route('**/api/history?**',route=>route.fulfill({status:503,body:'Synthetic read failure'}),{times:1});
  await page.locator('#next-history').click();
  await expect(page.getByRole('alert')).toContainText('Synthetic read failure');
  await expect(page.locator('#view-note')).toContainText('page 2');
  expect(await page.locator('#timeline .event-content').allTextContents()).toEqual(previous);
  await expect(page.locator('#previous-history')).toBeEnabled();
  await expect(page.locator('#next-history')).toBeFocused();
  await page.keyboard.press('Enter');await expect(page.locator('#timeline')).toContainText('History marker 409');
  await expect(page.getByRole('alert')).toHaveCount(0);
});


test('Claude string error metadata remains visible in Failures and retry durations are shown',async({page})=>{
  const claudeRoot=await mkdtemp(join(tmpdir(),'agentview-claude-browser-'));
  let process;
  try {
    await writeFile(join(claudeRoot,'session.jsonl'),await readFile('testdata/native-shapes/claude.jsonl'));
    process=spawn(resolve('bin/agentview'),['serve','--agent','claude','--dir',claudeRoot,'--include-content','--poll','100ms','--listen','127.0.0.1:0'],{stdio:['ignore','pipe','pipe']});
    const claudeURL=await new Promise((resolve,reject)=>{
      let output='';const timer=setTimeout(()=>reject(new Error('Claude fixture startup timeout')),10000);
      process.once('error',error=>{clearTimeout(timer);reject(error);});
      process.once('exit',code=>{clearTimeout(timer);reject(new Error('Fixture exited '+code));});
      process.stdout.on('data',data=>{output+=data;const match=output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);if(match){clearTimeout(timer);resolve(match[0]);}});
    });
    await page.goto(claudeURL);await page.locator('#tour-skip').click();
    await page.locator('#window').selectOption('all');await select(page,'PRIVATE_FIXTURE native title');
    await page.locator('#event-type').selectOption('failures');
    const result=page.locator('details.tool[data-call-i-d="error-string"]');
    await result.locator(':scope > summary').click();
    await expect(result.locator(':scope > .outcome')).toHaveText('Outcome: failure · native_is_error');
    await expect(result.locator(':scope > pre')).toContainText('PRIVATE_FIXTURE tool response');
    await page.locator('#metrics-tab').click();
    await expect(page.locator('.metric-row').filter({hasText:'Reported API duration excluding retries (ms)'})).toContainText('3,000');
  } finally {
    if(process && process.exitCode===null) await new Promise(resolve=>{process.once('exit',resolve);process.kill('SIGTERM');});
    await rm(claudeRoot,{recursive:true,force:true});
  }
});
