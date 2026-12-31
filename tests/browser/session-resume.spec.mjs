import {test,expect} from './verification-server.mjs';

const id = '0191880a-1234-7567-8abc-123456789abc';
const codex = [
  {type:'session_meta',payload:{id,cwd:'/demo/shop',git:{branch:'feature/checkout'}}},
  {type:'response_item',payload:{type:'message',role:'user',content:[{type:'input_text',text:'Fix the checkout totals'}]}}
];

test('only a user click copies the fixed Codex command; metadata mode keeps the request private',async({page,dashboard})=>{
  await page.addInitScript(() => {
    window.copies = [];
    Object.defineProperty(navigator,'clipboard',{value:{writeText:async text => window.copies.push(text)}});
  });
  await dashboard({'rollout-shop.jsonl':codex},false);
  const copy = page.getByRole('button',{name:'Copy resume command'});
  await expect(copy).toBeVisible();
  await expect(page.locator('#detail-title')).toBeHidden();
  await expect(page.locator('#detail-branch')).toBeHidden();
  await expect(page.locator('body')).not.toContainText('Fix the checkout totals');
  expect(await page.evaluate(() => window.copies)).toEqual([]);
  await copy.click();
  await expect(page.locator('#resume-feedback')).toContainText('Copied.');
  expect(await page.evaluate(() => window.copies)).toEqual([`codex resume ${id}`]);
});

test('display the title and recorded branch only when available, without replacing project or session ID',async({page,dashboard})=>{
  // Simulate an observer providing optional branch metadata, including on
  // releases that predate the branch decoder.
  await page.route('**/api/**', async route => {
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({response});
    const json = await response.json();
    for (const s of [...(json.sessions || []),json.session]) {
      if (s?.session_id === id) s.context = {...s.context,git_branch:'feature/checkout'};
    }
    await route.fulfill({response,json});
  });
  await dashboard({'rollout-shop.jsonl':codex});
  await expect(page.locator('#detail-title')).toHaveText('Fix the checkout totals');
  await expect(page.locator('#detail-branch')).toHaveText('Recorded branch: feature/checkout');
  await expect(page.locator('#detail-project')).toHaveText('shop');
  await expect(page.locator('#detail-id')).toHaveText(id);
});

test('Claude manual fallback is selectable and clears when switching away',async({page,dashboard})=>{
  await page.addInitScript(() => Object.defineProperty(navigator,'clipboard',{value:{
    writeText:async () => { throw new Error('unavailable'); }
  }}));
  const row = (sessionId,name) => ({type:'user',sessionId,cwd:'/demo/'+name,message:{role:'user',content:name}});
  await dashboard({'one.jsonl':[row(id,'first')],'two.jsonl':[row('not-a-uuid','second')]},true,'claude');
  await page.locator('.session-row').filter({hasText:'first'}).click();
  await page.locator('#copy-resume').click();
  await expect(page.locator('#resume-feedback code')).toHaveText(`claude --resume ${id}`);
  await page.locator('.session-row').filter({hasText:'second'}).click();
  await expect(page.locator('#copy-resume')).toBeHidden();
  await expect(page.locator('#resume-feedback')).toBeEmpty();
});

test('duplicate main sources are not resolved by title or filename',async({page,dashboard})=>{
  await dashboard({'rollout-one.jsonl':codex,'rollout-two.jsonl':codex});
  await page.locator('#inventory-view').selectOption('sources');
  await expect(page.locator('.session-row')).toHaveCount(2);
  await page.locator('.session-row').first().click();
  await page.locator('#history-tab').click();
  await expect(page.locator('#detail-id')).toHaveText(id);
  await expect(page.locator('#copy-resume')).toBeHidden();
});
