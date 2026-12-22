import {test,expect} from './verification-server.mjs';

function fixture() {
  const item = payload=>({type:'response_item',timestamp:new Date().toISOString(),payload});
  return {'rollout-tool.jsonl':[
    {type:'session_meta',timestamp:new Date().toISOString(),payload:{id:'inspector',cwd:'/demo'}},
    item({type:'function_call',call_id:'call-1',name:'exec_command',arguments:'{"cmd":"private-command"}'}),
    item({type:'function_call_output',call_id:'call-1',output:'{"exit_code":2,"output":"private-result"}'}),
    item({type:'function_call',call_id:'call-2',name:'exec_command',arguments:'{"cmd":"pending"}'})
  ]};
}

for (const content of [true,false]) test('inspector keeps matched evidence and boundaries · capture '+content,async({page,dashboard})=>{
  await dashboard(fixture(),content);
  const panel=page.locator('#inspector');
  const first=page.locator('.inspect-action').first();
  await first.click();
  await expect(panel).toBeVisible();
  await expect(panel).toContainText('Matched pair');
  await expect(panel).toContainText('call-1');
  await expect(panel).toContainText('Exit 2');
  if(content) {
    await expect(panel).toContainText('private-command');
    await expect(panel).toContainText('private-result');
  } else {
    await expect(panel).not.toContainText(/private-command|private-result/);
    await expect(panel).toContainText('Content not captured');
  }
  const trace=await page.locator('#timeline').boundingBox(),side=await panel.boundingBox();
  expect(trace.height).toBeGreaterThan(240);
  expect(trace.x+trace.width).toBeLessThanOrEqual(side.x+1);
  await page.keyboard.press('ArrowRight');
  await expect(panel).toContainText('call-2');
  await expect(panel).toContainText('No confirmed result');
  await page.keyboard.press('ArrowLeft');
  await expect(panel).toContainText('call-1');
  await page.keyboard.press('Escape');
  await expect(panel).toBeHidden();
  await expect(first).toBeFocused();
  const result = page.locator('.inspect-row > .tool-result').first();
  await result.locator(':scope > summary').click();
  await expect(result).toHaveJSProperty('open',true);
  await expect(panel).toBeHidden();
  await page.locator('.tool-result + .inspect-action').first().click();
  await page.locator('#metrics-tab').click();
  await expect(panel).toBeHidden();
  await page.locator('#history-tab').click();
  await page.setViewportSize({width:390,height:760});
  await first.click();
  await expect(panel).toBeVisible();
  expect(await panel.evaluate(el=>el.matches(':modal') && el.scrollWidth<=el.clientWidth+1)).toBeTruthy();
  await page.locator('#inspect-close').click();
  await expect(panel).toBeHidden();
});
