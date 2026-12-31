import {test,expect} from './verification-server.mjs';

const item = payload => ({type:'response_item',payload});
const user = text => item({type:'message',role:'user',content:[{type:'input_text',text}]});
const run = (call_id,cmd) => item({type:'function_call',call_id,name:'exec_command',arguments:JSON.stringify({cmd})});
const result = (call_id,exit_code) => item({type:'function_call_output',call_id,output:JSON.stringify({exit_code,output:`output ${call_id}`})});

test('jump between matched requests, outcomes, instructions and native usage around a compaction',async({dashboard,page})=>{
  await dashboard({'rollout-check.jsonl':[
    {type:'session_meta',payload:{id:'check',cwd:'/demo/shop'}},
    user('Fix checkout'),run('a','go test ./...'),result('a',1),run('b','go vet ./...'),
    {type:'token_usage_record',payload:{thread_token_usage:{input_tokens:90,cached_input_tokens:35,output_tokens:0}}},
    {type:'compacted',payload:{message:'Recorded checkpoint'}},
    user('Verify the fix'),run('c','go test ./...'),result('c',0),run('d','go vet ./...'),
    {type:'event_msg',payload:{type:'token_count',info:{model_context_window:128000,total_token_usage:{total_tokens:200}}}},
  ]});
  await page.locator('#work-open').click();
  const dialog = page.locator('#work-findings');
  await dialog.getByRole('button',{name:/Compaction ·/}).click();
  const record = dialog.locator('article');
  await expect(record).toContainText('context.compacted');
  const jump = async (name,text,n=0) => {
    await dialog.getByRole('button',{name}).nth(n).click();
    await expect(record).toContainText(text);
  };
  await jump(/^Request ·/,'go test ./...');
  await jump(/^Result: failure/,'output a');
  await jump(/^Result: success/,'output c');
  await jump(/^User message/,'Fix checkout');
  await jump(/^User message/,'Verify the fix',1);
  await jump(/^Usage ·/,'Codex thread total');
  await expect(record).toContainText('input 90, cache read 35, output 0');
  await jump(/^Usage ·/,'Codex token count',1);
  await expect(record).toContainText('Tokens: total 200');
  await expect(record).toContainText('Recorded context capacity: 128000 tokens');
  await expect(record).not.toContainText('input 0');
  await dialog.getByLabel('Repeated request across compaction').selectOption('1');
  await expect(dialog.getByText('Result unavailable')).toHaveCount(2);
  await expect(dialog.getByRole('button',{name:/^Result:/})).toHaveCount(0);
  await jump(/^Request ·/,'go vet ./...',1);
  await jump(/^Marker ·/,'context.compacted');
  await expect(dialog.getByRole('button',{name:/^Marker ·/})).toHaveAttribute('aria-pressed','true');
});

test('Claude message counters remain separate from private content in metadata mode',async({dashboard,page})=>{
  const row = {sessionId:'claude-demo',cwd:'/demo/shop'};
  await dashboard({'shop.jsonl':[
    {...row,type:'user',message:{role:'user',content:'private question'}},
    {...row,type:'assistant',message:{id:'m1',role:'assistant',content:[{type:'text',text:'private reply'}],
      usage:{input_tokens:3,cache_read_input_tokens:40,cache_creation_input_tokens:12,output_tokens:4}}},
    {...row,type:'system',subtype:'compact_boundary',content:'private boundary'},
  ]},false,'claude');
  const history = page.waitForResponse(response => new URL(response.url()).searchParams.get('usage') === '1');
  await page.locator('#work-open').click();
  const hidden = /private (question|reply|boundary)/;
  expect(await (await history).text()).not.toMatch(hidden);
  const dialog = page.locator('#work-findings');
  await dialog.getByRole('button',{name:/^Usage ·/}).click();
  await expect(dialog.locator('article')).toContainText('Claude message (input excludes cache reads and writes)');
  await expect(dialog.locator('article')).toContainText('input 3, cache read 40, cache write 12, output 4');
  await dialog.getByRole('button',{name:/^User message/}).click();
  await expect(dialog.locator('article')).toContainText('Content hidden.');
  await expect(dialog).not.toContainText(hidden);
  await expect(dialog.getByLabel('Repeated request across compaction')).toHaveCount(0);
});
