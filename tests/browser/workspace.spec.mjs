import {test, expect} from './verification-server.mjs';

const meta = id => [{type:'session_meta',timestamp:new Date().toISOString(),payload:{id,cwd:'/private/workspace'}}];
const files = {'rollout-alpha.jsonl':meta('alpha-synthetic'), 'rollout-beta.jsonl':meta('beta-synthetic')};

async function jump(page,query) {
  await page.keyboard.press('Control+k');
  const search = page.locator('#command-input');
  await expect(search).toBeFocused();
  await search.fill(query);
  await search.press('Enter');
}

test('kept tabs restore exact source and mode across reload while searches stay private',async ({page,dashboard})=>{
  await dashboard(files,false);
  await jump(page,'alpha-synthetic');
  await page.locator('#keep').click();
  await jump(page,'Metrics');
  await expect(page.locator('#metrics-tab')).toHaveClass(/active/);
  await jump(page,'beta-synthetic');
  await page.locator('#keep').click();
  await expect(page.locator('.kept-open')).toHaveCount(2);
  await page.locator('.kept-open').first().click();
  await expect(page.locator('#detail-id')).toHaveText('alpha-synthetic');
  await expect(page.locator('#metrics-tab')).toHaveClass(/active/);
  const state = await page.evaluate(()=>sessionStorage.getItem('agentview.tabs.v1'));
  expect(state).not.toMatch(/synthetic|private|workspace|token/);
  expect(JSON.parse(state).tabs).toHaveLength(2);
  await page.reload();
  await expect(page.locator('#detail-id')).toHaveText('alpha-synthetic');
  await expect(page.locator('#metrics-tab')).toHaveClass(/active/);
  await page.locator('.kept-close').first().click();
  await expect(page.locator('#detail-id')).toHaveText('beta-synthetic');
  await page.locator('.kept-close').click();
  await expect(page.locator('.kept-tab')).toHaveCount(0);
  await page.locator('#commands').click();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#command-input')).toHaveAttribute('aria-activedescendant','command-1');
  await page.keyboard.press('Escape');
  await expect(page.locator('#palette')).not.toBeVisible();
});

test('missing kept sources stay unavailable and can be removed',async ({page,dashboard})=>{
  await dashboard(files,false);
  await page.evaluate(()=>{
    const key='e'.repeat(32);
    sessionStorage.setItem('agentview.tabs.v1',JSON.stringify({active:key,tabs:[{key,mode:'live'}]}));
  });
  await page.reload();
  await expect(page.locator('.kept-open')).toBeDisabled();
  await expect(page.locator('.kept-open')).toContainText('Unavailable');
  await page.locator('.kept-close').click();
  await expect(page.locator('.kept-tab')).toHaveCount(0);
});
