import {test,expect} from './verification-server.mjs';

const source = id => [{type:'session_meta',timestamp:new Date().toISOString(),payload:{id,cwd:'/synthetic'}}];
const files = {'rollout-first.jsonl':source('first-session'),'rollout-second.jsonl':source('second-session')};
const ref = 'a'.repeat(32);

// Exercise the real metadata-only dashboard. Only the Mac bridge and the
// opaque references normally provided by its observer are simulated here.
async function reference(page, value) {
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch();
    const json = await response.json();
    for (const session of json.sessions) session.reveal_ref = value;
    await route.fulfill({response,json});
  });
}

async function install(page) {
  await reference(page,ref);
  await page.addInitScript(() => {
    window.mock = {calls:[], mode:'ok'};
    window.webkit = {messageHandlers:{reveal:{postMessage: async action => {
      mock.calls.push(action);
      if (action.action === 'close') return {closed:true};
      if (mock.mode === 'rejected') throw Error('PRIVATE_EXCEPTION');
      if (mock.mode === 'limit') return {unavailable:'limit'};
      if (mock.mode === 'empty') return {events:[],coverage:'0 visible',previous:'opaque-cursor'};
      if (mock.mode === 'cancel') return {cancelled:true};
      if (mock.mode === 'pending') await new Promise(resolve => { mock.finish = resolve; });
      if (action.action === 'earlier') return {coverage:'Earlier records',events:[
        {kind:'message.assistant',content:'PRIVATE_EARLIER',captured:true,clipped:true}]};
      const request = {kind:'tool.requested',tool:'exec_command',id:'req',call_id:'build',captured:true,content:'go test ./...'};
      return {coverage:'4 events shown',previous:'opaque-cursor',events:[
        {kind:'message.user',content:'PRIVATE_PROMPT <img src=x onerror=alert(1)>',captured:true},
        {kind:'message.assistant',content:'I’ll check the build.',captured:true},request,
        {kind:'tool.result',tool:'exec_command',id:'result',call_id:'build',captured:true,
          content:'PRIVATE_OUTPUT',request,correlation_status:'paired',error:true},
        {kind:'reasoning',content:'OMITTED_REASONING',captured:true}
      ]};
    }}}};
  });
}

test('browser-only metadata view has no reveal action',async({dashboard,page})=>{
  await dashboard(files,false);
  await expect(page.locator('#detail-id')).not.toHaveText('');
  await expect(page.locator('#reveal-open')).toBeHidden();
});

test('only the selected Mac source is revealed, paged, and cleared',async({dashboard,page})=>{
  await install(page);
  await dashboard(files,false);
  const dialog = page.locator('#reveal-dialog');
  const button = page.locator('#reveal-open');
  await expect(page.locator('.session-row')).toHaveCount(2);
  await expect(button).toBeVisible();
  const selected = await page.locator('#detail-id').textContent();
  await button.click();
  const first = await page.evaluate(()=>mock.calls[0]);
  expect(first).toEqual({action:'open',agent:'codex',id:expect.stringMatching(/^[a-f0-9]{32}$/),ref,session_id:selected});
  await expect(dialog).toContainText('PRIVATE_PROMPT <img');
  await expect(dialog.locator('img')).toHaveCount(0);
  await expect(dialog).not.toContainText('OMITTED_REASONING');
  await expect(page.locator('main')).not.toContainText('PRIVATE_');
  await expect(dialog).toContainText('PRIVATE_OUTPUT');
  await dialog.getByText('Matched input payload').click();
  await expect(dialog.locator('details pre')).toHaveText('go test ./...');
  await page.locator('#reveal-filter').selectOption('tool.');
  await expect(dialog.getByText(/PRIVATE_PROMPT/)).toBeHidden();
  await page.locator('#reveal-filter').selectOption('');
  await page.locator('#reveal-earlier').click();
  expect(await page.evaluate(()=>mock.calls.at(-1))).toEqual({...first,action:'earlier',previous:'opaque-cursor'});
  await expect(dialog).toContainText('PRIVATE_EARLIER');
  await expect(dialog).toContainText('clipped');
  await expect(dialog).not.toContainText('PRIVATE_PROMPT');
  await page.locator('#reveal-hide').click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('body')).not.toContainText('PRIVATE_');
  expect(await page.evaluate(()=>mock.calls.at(-1))).toEqual({action:'close'});
  expect(await page.evaluate(()=>JSON.stringify([localStorage,sessionStorage,location.href]))).not.toMatch(/PRIVATE_|opaque-cursor/);
  await page.locator('.session-row:not(.active)').click();
  await expect(page.locator('#detail-id')).not.toHaveText(selected);
  await expect(dialog).toBeHidden();
  expect(await page.evaluate(()=>mock.calls.length)).toBe(3);
});

test('late replies, native expiry, cancellation and disconnect cannot show old content',async({dashboard,page})=>{
  await install(page);
  await dashboard(files,false);
  const dialog = page.locator('#reveal-dialog');
  for (const mode of ['cancel','rejected','pending','ok']) {
    await page.evaluate(mode=>mock.mode=mode,mode);
    await page.locator('#reveal-open').click();
    if (mode === 'pending') {
      await page.keyboard.press('Escape');
      await page.evaluate(()=>mock.finish());
    } else if (mode === 'ok') {
      await expect(dialog).toContainText('PRIVATE_OUTPUT');
      await page.evaluate(()=>window.dispatchEvent(new Event('agentview-hide-reveal')));
    }
    await expect(dialog).toBeHidden();
    await expect(page.locator('body')).not.toContainText('PRIVATE_');
  }
  await page.locator('#reveal-open').click();
  await expect(dialog).toContainText('PRIVATE_OUTPUT');
  await page.route('**/api/sessions',route=>route.abort());
  await expect(dialog).toBeHidden();
  await expect(page.locator('body')).not.toContainText('PRIVATE_');
});

test('Rovo shows both messages and tool data inside a scrollable private window', async({dashboard,page})=>{
  await install(page);
  await dashboard({'demo/session_context.json':[{id:'demo',message_history:[{kind:'response',parts:[{part_kind:'text',content:'example'}]}]}]},false,'rovo');
  await page.locator('#reveal-open').click();
  await expect(page.locator('#reveal-events pre').first()).toBeInViewport();
  expect(await page.locator('#reveal-events').evaluate(e=>e.clientHeight)).toBeGreaterThan(60);
  await page.locator('#reveal-filter').selectOption('tool.');
  await expect(page.locator('#reveal-events article:visible').first()).toContainText('go test');
  await page.locator('#reveal-filter').selectOption('message.');
  await expect(page.locator('#reveal-events article:visible').first()).toContainText('PRIVATE_PROMPT');
  await page.keyboard.press('Escape');
  await expect(page.locator('#reveal-events')).toBeEmpty();
});

test('Reveal focuses the inspected call and expands its matching input',async({dashboard,page})=>{
  await install(page);
  const rows = [...source('demo'),
    {type:'response_item',payload:{type:'function_call',name:'exec_command',call_id:'build',arguments:'{}'}},
    {type:'response_item',payload:{type:'function_call_output',call_id:'build',output:'example'}}];
  await dashboard({'rollout-demo.jsonl':rows},false);
  await page.locator('.inspect-action').first().click();
  await page.locator('#reveal-open').click();
  await expect(page.locator('#reveal-dialog')).toContainText('Inspected call');
  expect(await page.evaluate(()=>mock.calls[0].focus)).toBe('build');
  await expect(page.locator('#reveal-dialog details pre')).toBeVisible();
});

test('private view explains an empty page and a bounded read failure',async({dashboard,page})=>{
  await install(page);
  await dashboard(files,false);
  await page.evaluate(()=>mock.mode='empty');
  await page.locator('#reveal-open').click();
  await expect(page.locator('#reveal-empty')).toContainText('Earlier events');
  await page.locator('#reveal-hide').click();
  await page.evaluate(()=>mock.mode='limit');
  await page.locator('#reveal-open').click();
  await expect(page.locator('#notice')).toContainText('private read limit');
  await expect(page.locator('#reveal-dialog')).toBeHidden();
  await expect(page.locator('body')).not.toContainText('PRIVATE_');
});

test('replacing the same session source clears revealed records',async({dashboard,page})=>{
  await install(page);
  await dashboard(files,false);
  const dialog = page.locator('#reveal-dialog');
  await page.locator('#reveal-open').click();
  await expect(dialog).toContainText('PRIVATE_OUTPUT');
  await reference(page,'b'.repeat(32));
  await expect(dialog).toBeHidden();
  await expect(page.locator('body')).not.toContainText('PRIVATE_');
  expect(await page.evaluate(()=>mock.calls.at(-1))).toEqual({action:'close'});
});
