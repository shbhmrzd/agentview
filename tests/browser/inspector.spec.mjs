import {test,expect} from './verification-server.mjs';
import {appendFile} from 'node:fs/promises';
import {join} from 'node:path';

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
  const requests = page.locator('#timeline .tool-request > summary');
  if (content) {
    await expect(requests.first()).toContainText('private-command');
    await expect(page.locator('#timeline .tool-result > summary')).toContainText('Exit 2');
  } else {
    await expect(page.locator('#timeline .tool-preview.preview-command')).toHaveCount(0);
    await expect(page.locator('#timeline')).not.toContainText('private-command');
  }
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

test('Claude file previews are inert, wrap on mobile and preserve expanded input and live updates', async ({page,dashboard}) => {
  const file = 'demo.jsonl';
  const row = (id, name, input) => ({type:'assistant', sessionId:'shop', timestamp:new Date().toISOString(),
    message:{role:'assistant', content:[{type:'tool_use',id,name,input}]}});
  const file_path = 'src/' + 'cart'.repeat(26) + '.ts';
  const dir = await dashboard({[file]:[row('a','Edit',{file_path,old_string:'hidden-old',new_string:'hidden-new'})]},true,'claude');
  await page.setViewportSize({width:390,height:810});
  const summary = page.locator('#timeline .tool-request > summary').first();
  await expect(summary).toContainText(file_path);
  await expect(summary).not.toContainText('hidden-new');
  expect(await summary.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
  await summary.click();
  await expect(page.locator('#timeline .tool-request > pre')).toContainText('hidden-new');
  await page.locator('#live-tab').click();
  await appendFile(join(dir,file), JSON.stringify(row('b','Bash',{command:'echo <b>demo</b>',description:'still available'}))+'\n');
  const live = page.locator('#timeline .preview-command');
  await expect(live).toHaveText('echo <b>demo</b>');
  await expect(live.locator('b')).toHaveCount(0);
  await live.click();
  await expect(page.locator('#timeline .tool-request[open] > pre')).toContainText('still available');
});
