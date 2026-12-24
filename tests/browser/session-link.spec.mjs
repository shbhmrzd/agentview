import {test,expect} from './verification-server.mjs';

const source = id => [{id,message_history:[{kind:'response',parts:[{part_kind:'text',content:'PRIVATE_EXAMPLE'}]}]}];
const files = {'first/session_context.json':source('first'), 'other/session_context.json':source('first-longer')};

async function openLink(page,dashboard,target,sources=files) {
  await page.addInitScript(value=>{ window.agentViewSession=value; },target);
  await dashboard(sources,false,'rovo',false);
  await expect(page.locator('#window')).toHaveValue('all');
  await expect(page.locator('#tour-dialog')).toBeHidden();
  await expect(page.locator('#reveal-dialog')).toBeHidden();
  await expect(page.locator('body')).not.toContainText('PRIVATE_EXAMPLE');
}

test('Mac session links use exact IDs and keep the dashboard in metadata mode',async({page,dashboard})=>{
  await openLink(page,dashboard,{agent:'rovo',id:'first'});
  await expect(page.locator('#detail-id')).toHaveText('first');
  await expect(page.locator('#selected-detail')).toBeVisible();
  expect(await page.evaluate(()=>[typeof window.agentViewSession,location.hash])).toEqual(['undefined','']);
});

test('a mismatched provider never opens a different source',async({page,dashboard})=>{
  await openLink(page,dashboard,{agent:'codex',id:'first'});
  await expect(page.locator('#notice')).toContainText('No exact session ID');
  await expect(page.locator('#selected-detail')).toBeHidden();
});

test('duplicate session links leave the choice to the user',async({page,dashboard})=>{
  await openLink(page,dashboard,{id:'first'},{
    'one/session_context.json':source('first'),'two/session_context.json':source('first')
  });
  await expect(page.locator('#notice')).toContainText('Multiple sources');
  await expect(page.locator('#selected-detail')).toBeHidden();
  await expect(page.locator('.session-row')).toHaveCount(2);
  await page.locator('.session-row').last().click();
  await expect(page.locator('#detail-id')).toHaveText('first');
  await expect(page.locator('#selected-detail')).toBeVisible();
});

async function delayedInventory(page) {
  let waiting = true;
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch();
    const json = await response.json();
    json.desktop_indexing = waiting ? {rovo:true, codex:true} : {codex:true};
    await route.fulfill({response,json});
  });
  return () => { waiting = false; };
}

test('links wait for both stores but can open while another provider is indexing',async({page,dashboard})=>{
  const finishRovo = await delayedInventory(page);
  await openLink(page,dashboard,{agent:'rovo',id:'first'});
  await expect(page.locator('#notice')).toContainText('Looking for your session');
  await expect(page.locator('#selected-detail')).toBeHidden();
  finishRovo();
  await expect(page.locator('#detail-id')).toHaveText('first');
  await expect(page.locator('#notice')).not.toContainText('Looking for your session');
});

test('manual selection cancels a pending link across inventory refreshes',async({page,dashboard})=>{
  const finishRovo = await delayedInventory(page);
  await openLink(page,dashboard,{agent:'rovo',id:'first'});
  await expect(page.locator('#notice')).toContainText('Looking for your session');
  await page.locator('#window').selectOption('all');
  await page.locator('.session-row').filter({hasText:'first-longer'}).click();
  finishRovo();
  await page.waitForResponse(response=>response.url().endsWith('/api/sessions'));
  await expect(page.locator('#detail-id')).toHaveText('first-longer');
  await expect(page.locator('#notice')).not.toContainText('Looking for your session');
});
