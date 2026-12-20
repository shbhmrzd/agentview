import {appendFile, readFile} from 'node:fs/promises';
import {join} from 'node:path';
import {expect, lines, test} from './verification-server.mjs';

// Synthetic Codex transcripts include skewed source clocks and a reused
// "check" call ID in parent and child.
async function codexFamily() {
  const files = {};
  for (const name of ['rollout-cart.jsonl','rollout-pricing.jsonl','rollout-tests.jsonl']) {
    const url = new URL('./fixtures/timeline/' + name,import.meta.url);
    files[name] = (await readFile(url,'utf8')).trim().split('\n').map(line => JSON.parse(line));
  }
  return files;
}

async function replay(page, sources = 3) {
  await page.locator('#agents-tab').click();
  const open = page.locator('.replay-open');
  await expect(open).toHaveCount(sources);
  const reads = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/history') reads.push(url.searchParams.get('id'));
  });
  await open.first().click();
  const box = page.locator('#av-replay');
  await expect(box.locator('.rp-list button').first()).toBeVisible();
  expect(reads).toHaveLength(1);
  const toggle = box.getByRole('button',{name:'Multi-agent timeline'});
  const panel = box.locator('#agent-timeline');
  const detail = panel.locator('.tl-inspector');
  const destination = (lane,index) => '[data-lane="' + lane + '"][data-index="' + index + '"]';
  const event = (lane,index) => panel.locator('button.tl-event' + destination(lane,index));
  const link = (lane,index) => detail.locator('button.tl-link' + destination(lane,index));
  return {box,reads,toggle,panel,detail,event,link};
}

test('follow two Codex branches, a verified return and the next parent action', async ({dashboard,page}) => {
  await dashboard(await codexFamily());
  const {panel,toggle,detail,event,link,reads} = await replay(page);
  await toggle.click();
  await expect(panel.locator('.tl-lane')).toHaveCount(3);
  expect(reads).toHaveLength(3);
  expect(new Set(reads).size).toBe(3);

  await event(0,3).click();
  await expect(detail).toContainText('Check how the delivery fee');
  await link(1,0).click();
  await expect(detail).toContainText('rollout-pricing.jsonl');
  await link(0,3).click();
  await expect(detail).toContainText('rollout-cart.jsonl');

  await event(0,9).click();
  await link(1,3).click();
  await expect(detail).toContainText('The threshold check uses');
  await expect(detail).toContainText('rollout-pricing.jsonl');
  await link(0,9).click();
  await expect(detail).toContainText('FINAL_ANSWER');
  await expect(detail).toContainText('rollout-cart.jsonl');
  await link(0,10).click();
  await expect(detail).toContainText('cents >= 5000');

  // A receipt and a wait alone cannot join the other child's answer.
  await event(2,3).click();
  await expect(detail).toContainText('The test reproduced');
  await expect(detail.locator('button.tl-link[data-lane="0"]')).toHaveCount(0);
  await event(2,1).click();
  await link(2,2).click();
  await expect(detail).toContainText('rollout-tests.jsonl');
  await expect(detail).toContainText('got a 400 cent charge');
  await event(0,7).click();
  await link(0,8).click();
  await expect(detail).toContainText('notification');

  await event(0,12).click();
  await link(0,13).click();
  await expect(detail).toContainText('ok  demo/cart  0.03s');
  await link(0,14).click();
  await expect(detail).toContainText('The threshold now includes');
  expect(reads).toHaveLength(3);
});

test('rewind removes future evidence, keyboard steps stay local and single replay is preserved', async ({dashboard,page}) => {
  await dashboard(await codexFamily());
  await page.locator('#theme-select').selectOption('dark');
  await page.setViewportSize({width:390,height:830});
  const {box,panel,toggle,detail,event,link,reads} = await replay(page);
  await toggle.click();
  await event(1,3).click();
  await expect(detail).toContainText('The threshold check uses');
  await panel.getByRole('button',{name:'Start timeline'}).click();
  await expect(detail).toContainText('Orders of 5000 cents');
  await expect(panel).not.toContainText(/The threshold check uses|rollout-pricing.jsonl|FINAL_ANSWER/);
  await expect(detail.locator('button.tl-link')).toHaveCount(0);
  await panel.getByRole('button',{name:'Next step'}).click();
  await expect(detail).toContainText('go test -run TestFreeDelivery');
  await expect(link(0,2)).toHaveCount(0);
  const slider = panel.getByRole('slider');
  await slider.press('ArrowRight');
  await expect(detail).toContainText('got a 400 cent charge');
  await slider.press('ArrowRight');
  await expect(detail).toContainText('Check how the delivery fee');
  await expect(link(1,0)).toHaveCount(0);
  await panel.getByRole('button',{name:'Show full timeline'}).click();
  await event(0,3).click();
  await expect(link(1,0)).toBeVisible();
  expect(await box.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
  await box.getByRole('button',{name:'Single transcript'}).click();
  await expect(panel).toBeHidden();
  await expect(box.locator('.rp-list button').first()).toBeVisible();
  expect(reads).toHaveLength(3);
});

test('source-local wait duration and highlighted dependencies stay inside the revealed records', async ({dashboard,page}) => {
  await dashboard(await codexFamily());
  const {panel,toggle,event,detail} = await replay(page);
  await toggle.click();
  const analysis = panel.locator('.tl-analysis');
  await analysis.locator('summary').click();
  await analysis.getByRole('button',{name:/2,000 ms/}).click();
  await expect(detail).toContainText('collaboration.wait_agent');
  await event(1,3).click();
  await panel.getByRole('button',{name:'Show dependency path'}).click();
  // The pricing reply depends on its launch. The tests branch is independent.
  await expect(event(0,3)).toHaveClass(/tl-path/);
  await expect(event(2,1)).not.toHaveClass(/tl-path/);
  await panel.getByRole('button',{name:'Start timeline'}).click();
  await expect(analysis).not.toContainText('2,000 ms');
  await panel.getByRole('button',{name:'Show full timeline'}).click();
  await expect(analysis).toContainText('2,000 ms');
});

test('check evidence links same-command failures to their own lanes and withholds future results', async ({dashboard,page}) => {
  await dashboard(await codexFamily());
  const {panel,toggle,detail,link} = await replay(page);
  await toggle.click();
  const findings = panel.locator('.tl-checks');
  const attempts = findings.locator('button.tl-check');
  const check = (lane,index) => findings.locator('button.tl-check[data-lane="' + lane + '"][data-index="' + index + '"]');
  await expect(attempts).toHaveCount(3);
  await findings.locator('summary').click();
  for (const [lane,filename] of [[0,'rollout-cart.jsonl'],[2,'rollout-tests.jsonl']]) {
    const failure = check(lane,2);
    await expect(failure).toContainText('Failed');
    await expect(failure).toContainText('go test -run TestFreeDelivery ./cart');
    await failure.click();
    await expect(detail).toContainText(filename);
    await expect(detail).toContainText('got a 400 cent charge');
    await link(lane,1).click();
    await expect(detail).toContainText(filename);
    await expect(detail).toContainText('go test -run TestFreeDelivery ./cart');
  }
  await expect(check(0,13)).toContainText('Passed');
  await check(0,13).click();
  await expect(detail).toContainText('ok  demo/cart  0.03s');

  await panel.getByRole('button',{name:'Start timeline'}).click();
  await expect(attempts).toHaveCount(0);
  await panel.getByRole('button',{name:'Next step'}).click();
  await expect(attempts).toHaveCount(1);
  await expect(check(0,1)).toContainText('Inconclusive');
  await expect(panel).not.toContainText(/got a 400 cent charge|0\.03s/);
  await panel.getByRole('button',{name:'Next step'}).click();
  await expect(attempts).toHaveCount(1);
  await expect(check(0,2)).toContainText('Failed');
});

test('metadata mode reads only the chosen parent and never exposes fixture payloads', async ({dashboard,page}) => {
  await dashboard(await codexFamily(),false);
  const {box,panel,toggle,reads} = await replay(page);
  await expect(toggle).toBeDisabled();
  await expect(panel).toBeHidden();
  await box.locator('.rp-list button').filter({hasText:'Launch receipt'}).first().click();
  await expect(box).not.toContainText(/TestFreeDelivery|cents >= 5000|The threshold check uses|FINAL_ANSWER/);
  expect(reads).toHaveLength(1);
});

for (const source of ['cart','pricing']) {
  test('new activity in ' + source + ' invalidates the timeline and clears child content', async ({dashboard,page}) => {
    const dir = await dashboard(await codexFamily());
    const {box,panel,toggle,detail,event} = await replay(page);
    await toggle.click();
    await event(1,2).click();
    await expect(detail).toContainText('func deliveryFee');
    const followup = {type:'response_item',payload:{type:'message',role:'user',content:'Check a different order.'}};
    await appendFile(join(dir,'rollout-' + source + '.jsonl'),lines([followup]));
    await expect(panel).toBeHidden();
    await expect(box).not.toContainText('func deliveryFee');
  });
}

test('cancelling an in-flight child read restores the parent and permits a new timeline', async ({dashboard,page}) => {
  await dashboard(await codexFamily());
  const {box,panel,toggle} = await replay(page);
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/api/history?*', async route => {
    await gate;
    await route.abort().catch(() => {});
  },{times:1});
  const started = page.waitForRequest('**/api/history?*');
  try {
    await toggle.click();
    await started;
    await box.getByRole('button',{name:'Cancel timeline'}).click();
    await expect(toggle).toBeFocused();
    await expect(panel).toBeHidden();
  } finally {
    release();
  }
  await toggle.click();
  await expect(panel.locator('.tl-lane')).toHaveCount(3);
});

for (const [state,continued,linked] of [
  ['completed',false,true],['async_launched',false,false],['completed',true,false],
]) {
  test('Claude shared session IDs · ' + state + (continued ? ' with further child work' : ''), async ({dashboard,page}) => {
    const text = text => ({type:'text',text});
    const row = (type,content,extra={}) => ({type,sessionId:'main',cwd:'/demo/cart',message:{content:[content]},...extra});
    const child = {agentId:'delivery'};
    const output = state === 'completed' ? 'Price checked' : 'Agent launched';
    await dashboard({
      'main.jsonl':[
        row('assistant',{type:'tool_use',id:'call',name:'Agent',input:{prompt:'Check the price'}}),
        row('user',{type:'tool_result',tool_use_id:'call',is_error:false,
          content:[text(output),text('agentId: delivery')]},{toolUseResult:{...child,status:state,
          content:[text(output)],totalTokens:100,totalToolUseCount:1,totalDurationMs:13}}),
        row('assistant',text('Parent reply'))],
      'main/subagents/agent-delivery.jsonl':[
        row('user',text('Check the price'),child),row('assistant',text('Price checked'),child),
        ...(continued ? [row('user',text('And taxes?'),child),row('assistant',text('Tax checked'),child)] : [])],
    },true,'claude');
    const {panel,toggle,detail,event,link} = await replay(page,2);
    await toggle.click();
    await expect(panel.locator('.tl-lane')).toHaveCount(2);
    await event(1,1).click();
    await expect(detail).toContainText('agent-delivery.jsonl');
    if (linked) {
      await link(0,1).click();
      await expect(detail).toContainText('main.jsonl');
      await expect(link(1,1)).toBeVisible();
    } else {
      await expect(link(0,1)).toHaveCount(0);
      if (continued) {
        await event(1,3).click();
        await expect(link(0,1)).toHaveCount(0);
      }
    }
  });
}
