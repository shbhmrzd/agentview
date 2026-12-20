import {appendFile} from 'node:fs/promises';
import {join} from 'node:path';
import {expect, lines, test} from './verification-server.mjs';

const cwd = '/demo/cart';
const session = (id, extra = {}) => ({type:'session_meta',payload:{id,cwd,...extra}});
const item = payload => ({type:'response_item',payload});
const reply = item({type:'message',role:'assistant',content:'Parent reply'});
const shell = (call_id, cmd, output, workdir = cwd) => [
  item({type:'function_call',call_id,name:'exec_command',arguments:JSON.stringify({cmd,workdir})}),
  item({type:'function_call_output',call_id,output:JSON.stringify({exit_code:0,output})}),
];
const launch = [
  item({type:'function_call',call_id:'launch',name:'collaboration.spawn_agent',arguments:'{"message":"Test cart"}'}),
  item({type:'function_call_output',call_id:'launch',output:'{"agent_id":"child","task_name":"/root/cart"}'}),
];
const patch = [
  item({type:'custom_tool_call',name:'apply_patch',call_id:'fix',
    input:'*** Begin Patch\n*** Update File: private_cart.go\n@@\n-old\n+new\n*** End Patch\n'}),
  item({type:'custom_tool_call_output',call_id:'fix',output:JSON.stringify({metadata:{exit_code:0},output:'Patch applied'})}),
];
const status = 'git status --porcelain=v2 --branch --untracked-files=all --ignore-submodules=none';
function bracketed(id, sha, cmd, workdir = cwd, changes = '') {
  const report = '# branch.oid ' + sha + '\n# branch.head main\n' + changes;
  return [
    ...shell(id+'-before',status,report,workdir),
    ...shell(id,cmd,'ok  cart  0.02s',workdir),
    ...shell(id+'-after',status,report,workdir),
  ];
}

async function workspace(page, child = false) {
  await expect(page.locator('#timeline')).toContainText('Parent reply');
  const reads = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history') reads.push(url.searchParams.get('id'));
  });
  await page.locator('#verification-open').click();
  const dialog = page.locator('#verification-dialog');
  if (child) {
    await dialog.getByLabel('Verification source').selectOption({index:1});
    await expect(dialog.locator('.verification-receipt')).toBeVisible();
  }
  await dialog.getByRole('button',{name:'Workspace revisions'}).click();
  const panel = dialog.locator('#revision-panel');
  await expect(panel).toBeVisible();
  // One small history per selected source. Opening revisions reuses those snapshots.
  expect(reads).toHaveLength(child ? 2 : 1);
  return panel;
}

async function compare(panel, label) {
  const picker = panel.getByLabel('Compare with');
  const option = picker.locator('option').filter({hasText:label}).first();
  await picker.selectOption({value:await option.getAttribute('value')});
}

test('a narrow pass and cached rerun do not replace the attempts on either side of an edit', async ({dashboard,page}) => {
  await dashboard({'rollout-parent.jsonl':[session('parent'),
    ...shell('before','go test ./...','ok  cart  0.01s'), ...patch,
    ...shell('narrow','go test -run TestCart ./pkg','ok  cart/pkg  0.02s'),
    ...shell('cached','go test ./...','ok  cart  (cached)'),
    ...shell('fresh','go test ./...','ok  cart  0.03s'), reply]});
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390,height:810});
  const panel = await workspace(page);
  await expect(panel.getByLabel('Compare with').locator('option:checked')).toContainText('This agent · Edit');
  const rows = panel.locator('details.revision-check');
  await expect(rows).toHaveCount(4);
  const before = panel.locator('.revision-check[data-relation="before-edit"][data-outcome="passed"]');
  await expect(before.locator(':scope > summary')).toContainText('go test ./...');
  await expect(before).toContainText('Rechecked by attempt 3');
  const after = panel.locator('.revision-check[data-relation="after-edit"]');
  await expect(after).toHaveCount(3);
  await expect(panel.locator('.revision-check[data-outcome="cached"]')).toContainText('go test ./...');
  const passes = panel.locator('.revision-check[data-relation="after-edit"][data-outcome="passed"]');
  await expect(passes).toHaveCount(2);
  await expect(passes.filter({hasText:'TestCart'})).toHaveCount(1);
  const fresh = passes.filter({hasText:'go test ./...'});
  await fresh.locator(':scope > summary').click();
  const records = fresh.locator('.verification-record');
  await expect(records.filter({hasText:'0.03s'})).toContainText('rollout-parent.jsonl');
  await expect(fresh).toContainText('{"cmd":"go test ./...","workdir":"/demo/cart"}');
  await expect(fresh).toContainText('Process exit 0');
  await expect(fresh).not.toContainText(/0\.01s|\(cached\)/);
  expect(await panel.evaluate(node => node.scrollWidth <= node.clientWidth+1)).toBe(true);
});

test('switching Git boundaries recomputes revision matches while keeping dirty evidence separate', async ({dashboard,page}) => {
  const first = 'a'.repeat(40), second = 'b'.repeat(40), dirty = 'e'.repeat(40);
  await dashboard({'rollout-parent.jsonl':[session('parent'),
    ...bracketed('a',first,'go test ./one'), ...bracketed('b',second,'go test ./two'),
    ...bracketed('dirty',dirty,'go test ./three',cwd,'? notes.txt\n'), reply]});
  const panel = await workspace(page);
  for (const [sha,match,other] of [[first,'./one','./two'],[second,'./two','./one']]) {
    await compare(panel,'This agent · Git ' + sha.slice(0,12));
    await expect(panel.locator('.revision-check[data-relation="at-revision"]')).toContainText(match);
    await expect(panel.locator('.revision-check[data-relation="different-revision"]')).toContainText(other);
    await expect(panel.locator('.revision-check[data-relation="dirty"]')).toContainText('./three');
  }
  await compare(panel,'This agent · Git ' + dirty.slice(0,12));
  await expect(panel.locator('.revision-check[data-relation="at-revision"]')).toHaveCount(0);
  await expect(panel.locator('.revision-check[data-relation="dirty-target"]')).toHaveCount(2);
  await expect(panel).toContainText('selected working copy had changes');
});

test('a child in another directory cannot verify the parent even at the same Git commit', async ({dashboard,page}) => {
  const sha = 'c'.repeat(40), elsewhere = '/demo/other';
  await dashboard({
    'rollout-parent.jsonl':[session('parent'),
      ...launch,
      ...bracketed('test',sha,'go test ./...'), reply],
    'rollout-child.jsonl':[session('child',{parent_thread_id:'parent',agent_path:'/root/cart',cwd:elsewhere}),
      ...bracketed('test',sha,'go test ./...',elsewhere)],
  });
  const panel = await workspace(page,true);
  await compare(panel,'Parent · Git ' + sha.slice(0,12));
  await expect(panel.locator('.revision-check[data-relation="at-revision"]')).toContainText('Parent');
  const child = panel.locator('.revision-check[data-relation="different-directory"]');
  await expect(child).toContainText('Child');
  await child.locator(':scope > summary').click();
  await expect(child).toContainText('rollout-child.jsonl');
  await expect(child).toContainText(elsewhere);
});

test('a matching Codex return orders the child check until its parent snapshot changes', async ({dashboard,page}) => {
  const answer = 'Ran the cart tests.';
  const result = item({type:'agent_message',author:'child',recipient:'parent',
    content:'Message Type: FINAL_ANSWER\nTask name: parent\nSender: child\nPayload:\n' + answer});
  const dir = await dashboard({
    'rollout-parent.jsonl':[session('parent'),...launch,result,...patch,reply],
    'rollout-child.jsonl':[session('child',{parent_thread_id:'parent',agent_path:'/root/cart'}),
      ...shell('test','pytest -q','1 passed in 0.05s'),item({type:'message',role:'assistant',content:answer})],
  });
  const panel = await workspace(page,true);
  await compare(panel,'Parent · Edit');
  const check = panel.locator('details.revision-check');
  await expect(check).toHaveAttribute('data-relation','before-edit');
  await check.locator(':scope > summary').click();
  await expect(check).toContainText('1 passed in 0.05s');
  await appendFile(join(dir,'rollout-parent.jsonl'),lines([item({type:'message',role:'user',content:'Please retry.'})]));
  await expect(page.locator('#verification-status')).toContainText('Parent activity changed');
  await expect(panel).toBeHidden();
  await expect(page.locator('#verification-dialog')).not.toContainText('1 passed in 0.05s');
});

for (const [state,relation] of [['completed','before-edit'],['async_launched','order-unknown']]) {
  test('Claude ' + state + ' preserves the ordering evidence for a child check and parent edit', async ({dashboard,page}) => {
    const row = (type,content,extra={}) => ({type,sessionId:'main',cwd,message:{content},...extra});
    const use = (id,name,input) => ({type:'tool_use',id,name,input});
    const result = (id,content) => ({type:'tool_result',tool_use_id:id,content,is_error:false});
    const text = text => ({type:'text',text});
    const agent = {agentId:'review'};
    const receipt = state === 'completed' ? 'Child reply' : 'Agent launched';
    await dashboard({
      'main.jsonl':[
        row('assistant',[use('launch','Agent',{prompt:'Test cart'})]),
        row('user',[result('launch',[text(receipt),text('agentId: review')])],
          {toolUseResult:{...agent,status:state,content:[text(receipt)],totalTokens:100,totalToolUseCount:1,totalDurationMs:13}}),
        row('assistant',[use('fix','Edit',{file_path:'cart.go',old_string:'old',new_string:'new'})]),
        row('user',[result('fix','Changed cart.go')]),
        row('assistant',[text('Parent reply')])],
      'main/subagents/agent-review.jsonl':[
        row('user',[text('Test cart')],agent),
        row('assistant',[use('test','Bash',{command:'pytest -q'})],agent),
        row('user',[result('test','2 passed in 0.03s')],agent)],
    },true,'claude');
    const panel = await workspace(page,true);
    await compare(panel,'Parent · Edit');
    const check = panel.locator('details.revision-check');
    await expect(check).toHaveAttribute('data-outcome','passed');
    await expect(check).toHaveAttribute('data-relation',relation);
    await check.locator(':scope > summary').click();
    await expect(check).toContainText('agent-review.jsonl');
    await expect(check).toContainText('2 passed in 0.03s');
    await panel.getByRole('button',{name:'Replay coordination'}).click();
    await expect(page.locator('#av-replay')).toBeVisible();
  });
}

test('metadata-only history withholds the revision, edit path and command', async ({dashboard,page}) => {
  const sha = 'd'.repeat(40), cmd = 'go test ./private-package';
  const history = page.waitForResponse('**/api/history?*');
  await dashboard({'rollout-parent.jsonl':[session('parent'),...patch,...bracketed('test',sha,cmd)]},false);
  await expect(page.locator('#timeline details.tool-result')).toHaveCount(4);
  const body = await (await history).text();
  for (const canary of [sha,cmd,status,'private_cart.go','context_cwd']) expect(body).not.toContain(canary);
  await page.locator('#verification-open').click();
  await expect(page.locator('#verification-status')).toContainText('--include-content');
  await expect(page.locator('#revision-panel')).toBeHidden();
  await expect(page.locator('body')).not.toContainText(/private_cart\.go|private-package|branch\.oid/);
});
