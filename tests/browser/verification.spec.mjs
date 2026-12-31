import {appendFile, writeFile} from 'node:fs/promises';
import {join} from 'node:path';
import {expect, lines, test} from './verification-server.mjs';

const session = (id, parent_thread_id) => ({type:'session_meta', payload:{id, parent_thread_id, cwd:'/demo/build'}});
const item = payload => ({type:'response_item', payload});
const message = (content, role = 'assistant') => item({type:'message', role, content});
const check = (call_id, exit_code, output) => [
  item({type:'function_call', call_id, name:'exec_command', arguments:JSON.stringify({cmd:'go test ./...', workdir:'/demo/build'})}),
  item({type:'function_call_output', call_id, output:JSON.stringify({exit_code, output})}),
];
const patch = [
  item({type:'custom_tool_call', name:'apply_patch', call_id:'patch',
    input:'*** Begin Patch\n*** Update File: retry.go\n@@\n-old\n+new\n*** End Patch\n'}),
  item({type:'custom_tool_call_output', call_id:'patch', output:JSON.stringify({metadata:{exit_code:0}, output:'Updated retry.go'})}),
];

test('Needs attention follows a child retry across pages and shows the subsequent edit', async ({dashboard, page}) => {
  await dashboard({
    'rollout-parent.jsonl':[session('parent'), ...check('initial', 0, 'PARENT_ONLY')],
    'rollout-child.jsonl':[session('child', 'parent'), message('Fix the failing test.', 'user'),
      ...check('initial', 1, '<b>CHILD_FAILURE</b>\nFAIL  example/pkg  0.01s'),
      ...Array.from({length:210}, (_, i) => message('Progress ' + i)),
      ...check('again', 0, 'ok  example/pkg  0.04s'), ...patch],
  });
  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#attention-open').click();
  await expect(page.locator('#attention-dialog .attention-source')).toContainText('child');
  const nextPage = page.waitForRequest(request => {
    const url = new URL(request.url());
    return url.pathname === '/api/history' && url.searchParams.has('cursor');
  });
  await page.locator('#attention-dialog .attention-verify').click();
  await expect(page.locator('#verification-dialog')).toBeVisible();
  await nextPage;
  await expect(page.locator('#verification-source')).toContainText('child');
  await expect(page.locator('#verification-source')).toContainText('Source ');
  await page.locator('.verification-item[data-kind="retry"]').first().click();
  const evidence = page.locator('#verification-evidence');
  await expect(evidence.locator('details summary').first()).toBeVisible();
  await expect(evidence).toContainText('{"cmd":"go test ./...","workdir":"/demo/build"}');
  await expect(evidence).toContainText('CHILD_FAILURE');
  await expect(evidence).toContainText('ok  example/pkg  0.04s');
  await expect(evidence).not.toContainText('PARENT_ONLY');
  await expect(evidence.locator('b').filter({hasText:'CHILD_FAILURE'})).toHaveCount(0);
  await page.locator('.verification-item[data-kind="edit"]').first().click();
  await expect(evidence).toContainText('retry.go');
  await page.locator('#verification-close').click();
  await expect(page.locator('#verification-dialog')).toBeHidden();
  await expect(page.locator('#attention-dialog')).toBeVisible();
  await expect(page.locator('.attention-verify')).toBeFocused();
  await expect(page.locator('#attention-count')).toHaveText('1');
});

test('a completion claim without a recorded check is discoverable with zero failures', async ({dashboard, page}) => {
  const file = 'rollout-claim.jsonl';
  const dir = await dashboard({[file]:[session('claim'), message('Fix the retry logic.', 'user'), message('Done.')]});
  await expect(page.locator('#timeline')).toContainText('Done.');
  await expect(page.locator('#attention-count')).toHaveText('0');
  await page.locator('#verification-open').click();
  await expect(page.locator('.verification-item[data-kind="claim"]')).toHaveCount(1);
  await expect(page.locator('#verification-evidence blockquote')).toHaveText('Done.');

  // The live inventory retains the initial identity even after a conflicting
  // metadata row. Refresh must discard earlier evidence from that source.
  await appendFile(join(dir, file), lines([session('different-owner')]));
  const read = page.waitForResponse('**/api/history?*');
  await page.locator('#verification-refresh').click();
  expect((await (await read).json()).owner_conflict).toBe(true);
  await expect(page.locator('#verification-status')).toContainText(/identit|conflict|owner/i);
  await expect(page.locator('.verification-item')).toHaveCount(0);
  await expect(page.locator('#verification-dialog')).not.toContainText('Done.');
});

test('metadata-only verification explains the opt-in without another transcript read', async ({dashboard, page}) => {
  await dashboard({'rollout-private.jsonl':[session('private'), ...check('test', 1, 'PRIVATE_FAILURE'), message('PRIVATE_REPLY')]}, false);
  await expect(page.locator('#timeline details.tool-result')).toHaveCount(1);
  const requests = [];
  page.on('request', request => {
    const {pathname} = new URL(request.url());
    if (pathname === '/api/history' || pathname === '/api/investigation') requests.push(pathname);
  });
  await page.locator('#verification-open').click();
  await expect(page.locator('#verification-status')).toContainText('--include-content');
  await expect(page.locator('.verification-item')).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText(/PRIVATE_FAILURE|PRIVATE_REPLY/);
  await expect(page.locator('#verification-dialog')).not.toContainText('go test ./...');
  expect(requests).toEqual([]);
});

test('Codex turn contexts keep identical commands in different directories separate', async ({dashboard,page}) => {
  const run = (turn_id, cwd, code, output) => [
    {type:'turn_context',payload:{turn_id,cwd}},
    item({type:'function_call',call_id:turn_id,name:'exec_command',arguments:'{"cmd":"go test ./..."}'}),
    item({type:'function_call_output',call_id:turn_id,output:JSON.stringify({exit_code:code,output})}),
  ];
  await dashboard({'rollout-switch.jsonl':[
    session('switch'), ...run('a','/one',1,'FAIL  one/pkg  0.01s'),
    ...run('b','/two',0,'ok  two/pkg  0.01s'), message('Finished both runs.'),
  ]});
  await expect(page.locator('#timeline')).toContainText('Finished both runs.');
  await page.locator('#verification-open').click();
  const items = page.locator('#verification-dialog .verification-item');
  await items.filter({hasText:'No matching retry recorded'}).click();
  await expect(page.locator('#verification-evidence')).toContainText('Recorded context: /one');
  await items.filter({hasText:'Go check passed'}).click();
  await expect(page.locator('#verification-evidence')).toContainText('Recorded context: /two');
  await expect(items.filter({hasText:'Matching rerun passed'})).toHaveCount(0);
});

test('Claude check in a different checkout does not recover a failure or support the final claim', async ({dashboard,page}) => {
  const row = (cwd,role,content) => ({type:role, sessionId:'switch', cwd, message:{role,content}});
  const run = (cwd,id,failed) => [
    row(cwd,'assistant',[{type:'tool_use',id,name:'Bash',input:{command:'go test ./...'}}]),
    row(cwd,'user',[{type:'tool_result',tool_use_id:id,is_error:failed,
      content:failed ? 'FAIL  first/pkg  0.01s' : 'ok  second/pkg  0.01s'}]),
  ];
  await dashboard({'claude.jsonl':[
    row('/first','user','Check both worktrees.'),
    ...run('/first','a',true), ...run('/second','b',false), row('/second','assistant','All tests passed.'),
  ]},true,'claude');
  await expect(page.locator('#timeline')).toContainText('All tests passed.');
  await page.locator('#verification-open').click();
  const items = page.locator('#verification-dialog .verification-item');
  await expect(items.filter({hasText:'Claim with separate check evidence'})).toHaveCount(1);
  await expect(items.filter({hasText:'Matching rerun passed'})).toHaveCount(0);
  await items.filter({hasText:'No matching retry recorded'}).click();
  const evidence = page.locator('#verification-evidence');
  await expect(evidence).toContainText('Recorded context: /first');
  await expect(evidence).toContainText('FAIL  first/pkg');
  await expect(evidence).not.toContainText('second/pkg');
  await items.filter({hasText:'Go check passed'}).click();
  await expect(evidence).toContainText('Recorded context: /second');
  await expect(evidence).toContainText('ok  second/pkg');
});

test('Claude keeps a later narrow run separate from a check that predates an edit', async ({dashboard, page}) => {
  const row = (role, content) => ({type:role, sessionId:'demo-claude', message:{role, content}});
  const use = (id, name, input) => row('assistant', [{type:'tool_use', id, name, input}]);
  const result = (tool_use_id, content) => row('user', [{type:'tool_result', tool_use_id, is_error:false, content}]);
  await dashboard({'claude.jsonl':[
    row('user', 'Update checkout and run the tests.'),
    use('before','Bash',{command:'go test ./...'}), result('before','ok  cart  0.01s'),
    use('change','Edit',{file_path:'checkout.go', old_string:'wrong', new_string:'right'}),
    result('change','Updated checkout.go'),
    use('after','Bash',{command:'go test -run TestOne ./pkg'}), result('after','ok  cart/pkg  0.02s'),
    row('assistant','All tests passed.'),
  ]}, true, 'claude');
  await expect(page.locator('#timeline')).toContainText('All tests passed.');
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390,height:810});
  await page.locator('#verification-open').click();
  const dialog = page.locator('#verification-dialog');
  await dialog.locator('[data-kind="edit"]').click();
  await expect(page.locator('#verification-evidence')).toContainText('Edit after passing check');
  await expect(page.locator('#verification-evidence')).toContainText('checkout.go');
  await expect(page.locator('#verification-evidence')).not.toContainText('TestOne');
  await dialog.getByLabel('Filter verification findings').selectOption('check');
  await expect(page.locator('#verification-evidence')).toContainText('TestOne');
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
});

test('cancellation and disconnect remove evidence and do not affect underlying filters', async ({dashboard, page}) => {
  await dashboard({'rollout-read.jsonl':[session('cancel'),...check('a',1,'VERIFY_CANARY')]});
  await expect(page.locator('#timeline details.tool-result')).toHaveCount(1);
  await page.locator('#trace-search').fill('keep this search');
  let release;
  const wait = new Promise(resolve => { release = resolve; });
  await page.route('**/api/history?*', async route => {
    await wait;
    await route.abort().catch(() => {});
  }, {times:1});
  const pending = page.waitForRequest('**/api/history?*');
  await page.locator('#verification-open').click();
  await pending;
  await page.locator('#verification-refresh').click();
  await expect(page.locator('#verification-status')).toContainText('cancelled');
  release();
  await page.locator('#verification-refresh').click();
  await expect(page.locator('#verification-evidence')).toContainText('VERIFY_CANARY');
  await page.route('**/api/sessions', route => route.abort());
  await expect(page.locator('#verification-status')).toContainText('disconnected');
  await expect(page.locator('#verification-dialog')).not.toContainText('VERIFY_CANARY');
  await page.keyboard.press('Escape');
  await expect(page.locator('#trace-search')).toHaveValue('keep this search');
});

test('overlapping identical tool calls show exact inputs in source order without suggesting recovery', async ({dashboard,page}) => {
  const pair = (id, code) => [
    item({type:'function_call', name:'exec_command', call_id:id, arguments:'{"cmd":"npm run lint"}'}),
    item({type:'function_call_output', call_id:id, output:JSON.stringify({exit_code:code, output:'result ' + id})}),
  ];
  const [a, ar] = pair('a', 1), [b, br] = pair('b', 0);
  await dashboard({'rollout-overlap.jsonl':[session('overlap'), a, b, br, ar]});
  await expect(page.locator('#attention-count')).toHaveText('1');
  await page.locator('#verification-open').click();
  const entry = page.locator('.verification-item[data-kind="retry"]');
  await expect(entry).toContainText('Tool retry uncertain');
  await expect(entry).toContainText('Events 1–4');
  await expect(page.locator('.verification-order')).toHaveText(['1','2','3','4']);
  await expect(page.locator('#verification-evidence')).toContainText('{"cmd":"npm run lint"}');
});

const shellCheck = (call_id,cmd,output,exit_code=0) => [
  item({type:'function_call',call_id,name:'exec_command',arguments:JSON.stringify({cmd,workdir:'/demo/build',yield_time_ms:500})}),
  item({type:'function_call_output',call_id,output:JSON.stringify({exit_code,output})}),
];

test('pytest shows the matching retry and the final claim with its own recorded results', async ({dashboard,page}) => {
  const cmd = 'python3 -m pytest -q tests/test_cart.py';
  await dashboard({'rollout-cart.jsonl':[session('cart'),message('Test checkout.','user'),
    ...shellCheck('first',cmd,'1 failed in 0.01s',1), ...shellCheck('retry',cmd,'2 passed in 0.02s'),
    message('All tests passed.')]});
  await page.locator('#verification-open').click();
  const evidence = page.locator('#verification-evidence');
  await expect(evidence).toContainText('Claim follows a passing pytest check');
  await page.locator('.verification-item[data-kind=retry]').click();
  await expect(evidence).toContainText('Matching rerun passed');
  await expect(evidence).toContainText(cmd);
  await expect(evidence).toContainText('1 failed in 0.01s');
  await expect(evidence).toContainText('2 passed in 0.02s');
});

test('npm script success alone stays inconclusive beside a passing Jest run', async ({dashboard,page}) => {
  await dashboard({'rollout-node.jsonl':[session('node'),
    ...shellCheck('suite','npm test','Test Suites: 1 passed, 1 total\nTests: 2 passed, 2 total'),
    ...shellCheck('script','npm run test:e2e','Script completed')]});
  await page.locator('#verification-open').click();
  const evidence = page.locator('#verification-evidence');
  await expect(evidence).toContainText('Check inconclusive');
  await expect(evidence).toContainText('npm run test:e2e');
  await page.locator('.verification-item').filter({hasText:'npm check passed'}).click();
  await expect(evidence).toContainText('Tests: 2 passed, 2 total');
  await expect(evidence).not.toContainText('Script completed');
});

test('Maven and Gradle reports keep build success, test evidence and cached reruns distinct', async ({dashboard,page}) => {
  await dashboard({'rollout-jvm.jsonl':[session('jvm'),
    ...shellCheck('mvn','./mvnw test','[INFO] Tests run: 1, Failures: 0, Errors: 0, Skipped: 0\n[INFO] BUILD SUCCESS'),
    ...shellCheck('fresh','gradle test','> Task :test\nCartTest > total PASSED\nBUILD SUCCESSFUL in 7s'),
    ...shellCheck('cached','./gradlew :shop:test','> Task :shop:test UP-TO-DATE\nBUILD SUCCESSFUL in 5s'),
    ...shellCheck('build','mvn verify','[INFO] BUILD SUCCESS')]});
  await page.locator('#verification-open').click();
  const evidence = page.locator('#verification-evidence');
  await expect(evidence).toContainText('Check inconclusive');
  await expect(evidence).toContainText('mvn verify');
  for (const [title,summary] of [['Gradle check passed','CartTest > total PASSED'],
    ['Maven check passed','Tests run: 1'], ['Cached check','UP-TO-DATE']]) {
    await page.locator('.verification-item').filter({hasText:title}).click();
    await expect(evidence).toContainText(summary);
    await expect(evidence).not.toContainText('mvn verify');
  }
});

const launch = [
  item({type:'function_call',call_id:'launch',name:'collaboration.spawn_agent',arguments:'{"message":"Run the cart tests"}'}),
  item({type:'function_call_output',call_id:'launch',output:'{"agent_id":"child","task_name":"/root/cart"}'}),
];
const codexFamily = () => ({
  'rollout-parent.jsonl':[session('parent'),message('Test checkout.','user'),...launch,
    ...shellCheck('test','pytest -q','1 failed in 0.04s',1),...patch,message('Done.')],
  'rollout-child.jsonl':[{type:'session_meta',payload:{id:'child',parent_thread_id:'parent',agent_path:'/root/cart',cwd:'/demo/other'}},
    shellCheck('test','pytest -q','')[0],
    item({type:'function_call_output',call_id:'test',output:'Wall time: 1 second\nProcess exited with code 0\nFinal output:\n2 passed in 0.12s'}),...patch],
});

test('delegated verification reads only the selected child and preserves the parent finding', async ({dashboard,page}) => {
  await dashboard(codexFamily());
  await expect(page.locator('#timeline')).toContainText('Done.');
  const reads = [];
  page.on('request',r => {
    const url = new URL(r.url());
    if (url.pathname === '/api/history') reads.push(url.searchParams.get('id'));
  });
  await page.locator('#verification-open').click();
  const picker = page.getByLabel('Verification source');
  const evidence = page.locator('#verification-evidence');
  await expect(picker).toContainText('/root/cart');
  await expect(evidence).toContainText('Claim with incomplete tool evidence');
  await page.getByLabel('Filter verification findings').selectOption('retry');
  await expect(evidence).toContainText('No matching retry recorded');
  expect(reads).toHaveLength(1);
  await picker.selectOption({index:1});
  await expect(evidence).toContainText('pytest check passed');
  await expect(evidence).toContainText('2 passed in 0.12s');
  await expect(evidence).toContainText('Later edit in child');
  await expect(evidence).toContainText('shared workspace revision');
  await expect(evidence).not.toContainText('1 failed');
  await expect(page.locator('.verification-receipt')).toContainText('Run the cart tests');
  await expect(page.locator('.verification-receipt')).toContainText('Later parent edit');
  await expect(page.locator('#verification-body')).toContainText('edit after launch');
  expect(reads).toHaveLength(2);
  expect(reads[0]).not.toBe(reads[1]);
  await picker.selectOption('parent');
  await expect(page.getByLabel('Filter verification findings')).toHaveValue('retry');
  await expect(evidence).toContainText('1 failed in 0.04s');
  await expect(evidence).not.toContainText('2 passed');
  expect(reads).toHaveLength(2);
});

test('Claude child shares the session ID but retains separate result and request provenance', async ({dashboard,page}) => {
  const row = (type,content,extra={}) => ({type,sessionId:'main',message:{content},...extra});
  const use = (id,name,input) => ({type:'tool_use',id,name,input});
  const result = (id,content) => ({type:'tool_result',tool_use_id:id,content,is_error:false});
  const text = text => ({type:'text',text});
  const agent = {agentId:'review'};
  await dashboard({
    'main.jsonl':[
      row('assistant',[use('launch','Agent',{prompt:'Run the Maven tests'})]),
      row('user',[result('launch',[text('review result'),text('agentId: review')])],
        {toolUseResult:{...agent,status:'completed',content:[text('review result')],totalTokens:100,totalToolUseCount:1,totalDurationMs:13}}),
      row('assistant',[use('fix','Edit',{file_path:'cart.java',old_string:'old',new_string:'new'})]),
      row('user',[result('fix','Changed cart.java')]),
      row('assistant',[text('Parent reply')])],
    'main/subagents/agent-review.jsonl':[
      row('user',[text('Run the Maven tests')],agent),
      row('assistant',[use('build','Bash',{command:'mvn test'})],agent),
      row('user',[result('build','[INFO] Tests run: 2, Failures: 0, Errors: 0, Skipped: 0')],agent)]
  },true,'claude');
  await expect(page.locator('#timeline')).toContainText('Parent reply');
  await page.setViewportSize({width:390,height:810});
  await page.locator('#verification-open').click();
  const picker = page.getByLabel('Verification source');
  await expect(picker).toContainText('review');
  await picker.selectOption({index:1});
  const dialog = page.locator('#verification-dialog');
  await expect(dialog.locator('#verification-evidence')).toContainText('Maven check passed');
  await expect(dialog.locator('#verification-evidence')).toContainText('agent-review.jsonl');
  await expect(dialog.locator('.verification-receipt')).toContainText('Run the Maven tests');
  await expect(dialog).toContainText('edit after the child returned');
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth+1)).toBeTruthy();
});

test('a late child history response cannot replace a restored parent view', async ({dashboard,page}) => {
  await dashboard(codexFamily());
  await page.locator('#verification-open').click();
  const picker = page.getByLabel('Verification source');
  await expect(picker).toBeVisible();
  let release;
  const gate = new Promise(resolve => {release=resolve;});
  let reached;
  const reading = new Promise(resolve => {reached=resolve;});
  await page.route('**/api/history?*', async route => {
    const response = await route.fetch();
    reached();
    await gate;
    await route.fulfill({response}).catch(() => {});
  },{times:1});
  await picker.selectOption({index:1});
  await reading;
  await picker.selectOption('parent');
  release();
  await expect(page.locator('#verification-evidence')).toContainText('Claim with incomplete tool evidence');
  await expect(page.locator('#verification-body')).not.toContainText('2 passed in 0.12s');
});

test('a duplicate source clears displayed child checks and prevents reopening the old link', async ({dashboard,page}) => {
  const files = codexFamily();
  const dir = await dashboard(files);
  await page.locator('#verification-open').click();
  const picker = page.getByLabel('Verification source');
  await picker.selectOption({index:1});
  await expect(page.locator('#verification-body')).toContainText('2 passed in 0.12s');
  await writeFile(join(dir,'rollout-copy.jsonl'),lines(files['rollout-child.jsonl']));
  await expect(page.locator('#verification-status')).toContainText('delegation changed');
  await expect(page.locator('#verification-body')).not.toContainText('2 passed in 0.12s');
  await page.locator('#verification-refresh').click();
  await expect(page.locator('#verification-body')).toContainText('unique paired receipt');
  await expect(picker).toHaveCount(0);
});

test('new parent activity blocks a child read against the old launch snapshot', async ({dashboard,page}) => {
  const dir = await dashboard(codexFamily());
  await page.locator('#verification-open').click();
  const picker = page.getByLabel('Verification source');
  await expect(picker).toBeVisible();
  await appendFile(join(dir,'rollout-parent.jsonl'),lines([
    item({type:'function_call',call_id:'resume',name:'collaboration.followup_task',
      arguments:'{"target":"/root/cart","message":"Work on a new task"}'})]));
  await expect(page.locator('#verification-new')).toBeVisible();
  const reads = [];
  page.on('request', r => { if (new URL(r.url()).pathname === '/api/history') reads.push(r.url()); });
  await picker.selectOption({index:1});
  await expect(page.locator('#verification-status')).toContainText('Parent activity changed');
  await expect(page.locator('#verification-body')).not.toContainText('2 passed');
  expect(reads).toHaveLength(0);
});
