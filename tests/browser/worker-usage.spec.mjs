import {test,expect} from './verification-server.mjs';

test('Agents keeps Codex parent and worker counters separate in metadata mode',async({dashboard,page})=>{
  const meta = (id,extra={}) => ({type:'session_meta',payload:{id,cwd:'/demo/shop',...extra}});
  const usage = total_tokens => ({type:'token_usage_record',payload:{thread_token_usage:{
    total_tokens,input_tokens:95,cached_input_tokens:80,output_tokens:total_tokens-95,
  }}});
  const message = {type:'response_item',payload:{type:'message',role:'assistant',content:'HIDDEN_RESPONSE'}};
  await dashboard({
    'rollout-main.jsonl':[meta('parent'),message,usage(100)],
    'rollout-worker.jsonl':[meta('worker',{parent_thread_id:'parent',agent_path:'/root/review'}),message,
      usage(110),usage(120),{type:'event_msg',payload:{type:'token_count',info:{total_token_usage:{total_tokens:999}}}}],
    'rollout-other.jsonl':[meta('other',{parent_thread_id:'parent'}),message],
  },false);
  await page.locator('#agents-tab').click();
  const tree = page.locator('.agent-tree');
  const summary = id => tree.locator('.tree-node > summary').filter({has:page.locator('.tree-identity').filter({hasText:id})});
  await expect(summary('parent').locator('.tree-token-total')).toHaveText('100 cumulative tokens');
  await expect(summary('other').locator('.tree-token-total')).toHaveText('Token total unavailable');
  const worker = summary('worker');
  await expect(worker).toContainText('May include inherited usage');
  const node = worker.locator('..');
  if (await node.getAttribute('open') != null) await worker.click();
  await expect(worker.locator('.tree-token-total')).toHaveText('120 cumulative tokens');
  await expect(tree).not.toContainText('220 cumulative tokens');
  await expect(tree).not.toContainText('HIDDEN_RESPONSE');
  await worker.click();
  await node.getByText('Inspect usage',{exact:true}).click();
  const detail = node.locator('.tree-usage');
  await expect(detail).toContainText('Codex cumulative thread usage');
  await expect(detail).toContainText('Cache read tokens80');
  await expect(detail).toContainText('Output tokens25');
  await expect(detail).toContainText('Reasoning output tokensUnavailable');
  await page.setViewportSize({width:390,height:844});
  await expect.poll(() => detail.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
});

test('Claude updated message counters and provider estimate retain their scope',async({dashboard,page})=>{
  const row = {sessionId:'claude-demo',cwd:'/demo/shop'};
  const report = output_tokens => ({...row,type:'assistant',message:{id:'same',role:'assistant',
    content:[{type:'text',text:'PRIVATE_REPLY'}],
    usage:{input_tokens:3,cache_read_input_tokens:40,cache_creation_input_tokens:12,output_tokens}}});
  await dashboard({'shop.jsonl':[report(2),report(4),{...row,type:'cost-state',totalCostUSD:0.0123}]},false,'claude');
  await page.locator('#agents-tab').click();
  const tree = page.locator('.agent-tree');
  await expect(tree.locator('.tree-token-total')).toHaveText('59 reported tokens');
  await tree.getByText('Inspect usage',{exact:true}).click();
  const detail = tree.locator('.tree-usage');
  await expect(detail).toContainText('Claude message totals');
  await expect(detail).toContainText('Cache write tokens12');
  await expect(detail).toContainText('Provider estimate (USD)0.0123');
  await expect(detail).toContainText('not a bill');
  await expect(tree).not.toContainText('PRIVATE_REPLY');
});
