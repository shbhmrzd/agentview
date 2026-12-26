import {test as base, expect} from '@playwright/test';
import {once} from 'node:events';
import {spawn} from 'node:child_process';
import {resolve,join} from 'node:path';
import {cp,readFile,appendFile} from 'node:fs/promises';

const demo = resolve('testdata/unified-demo');
const workflow = join(demo, 'workflow.json');
const test = base.extend({
  includeContent: [true,{option:true}],
  workspace: async ({page,includeContent}, use, testInfo) => {
    const dir = testInfo.outputPath('source');
    await cp(demo,dir,{recursive:true});
    const args = ['serve','--listen','127.0.0.1:0','--poll','100ms'];
    if (includeContent) args.push('--include-content');
    const server = spawn(resolve('bin/agentview'),args,{
      stdio:['ignore','pipe','pipe'],
      env:{...process.env, HOME:dir, CODEX_HOME:join(dir,'codex'), CLAUDE_CONFIG_DIR:join(dir,'claude')}
    });
    server.stderr.resume();
    try {
      const [line] = await once(server.stdout,'data');
      const url = String(line).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0];
      await page.goto(url);
      await page.locator('#tour-skip').click();
      await page.locator('[data-provider="all"]').click();
      await page.locator('#window').selectOption('all');
      await expect(page.locator('#session-list button')).toHaveCount(2);
      await page.locator('#inv-open').click();
      await use({page,dir});
    } finally {
      if (server.pid && server.exitCode === null && server.signalCode === null) {
        const exited = once(server,'exit');
        server.kill('SIGTERM');
        await exited;
      }
    }
  }
});

test('a check and edit under different Claude owners invalidate a pinned comparison', async ({workspace}) => {
  const {page,dir} = workspace;
  await page.locator('#inv-pin').click();
  await page.keyboard.press('Escape');
  await page.locator('#session-list button').last().click();
  await page.locator('#inv-open').click();
  await page.locator('#inv-pin').click();
  const host = page.locator('#inv-compare');
  await host.getByText('Compare pins').click();
  await expect(host).toContainText('Session comparison');

  // Restore the original session ID on the final record. The inventory alone
  // cannot reveal that another owner supplied the test result.
  const rows = [
    {type:'tool_use',id:'check',name:'Bash',input:{command:'go test ./...'}},
    {type:'tool_result',tool_use_id:'check',is_error:false,content:'ok'},
    {type:'tool_use',id:'change',name:'Edit',input:{file_path:'private.go'}},
    {type:'tool_result',tool_use_id:'change',is_error:false,content:'done'},
  ];
  await appendFile(join(dir,'claude/projects/review.jsonl'),rows.map((block,i) => {
    const role = i%2 ? 'user' : 'assistant';
    return JSON.stringify({type:role,sessionId:i<2 ? 'other-owner' : 'demo-claude-review',
      message:{role,content:[block]}});
  }).join('\n') + '\n');
  await host.getByText('Refresh comparison').click();
  await expect(host).toContainText('missing or conflicting session or agent identities');
  await expect(host.locator('.cmp-grid')).toHaveCount(0);
  await expect(host).not.toContainText('private.go');
});

test('a failed Codex call and a successful Claude read share a call ID without sharing evidence', async ({workspace}) => {
  const {page} = workspace;
  const lookups = [];
  page.on('request',req => {
    const url = new URL(req.url());
    if (url.pathname === '/api/investigation') lookups.push(url);
  });
  await page.locator('#inv-content').check();
  await page.locator('#inv-file').setInputFiles(workflow);
  await expect(page.locator('#inv-summary')).toContainText('6 of 6 operations linked · 2 local sessions');
  await expect(page.locator('#inv-detail')).toContainText('Run TestRetryDelay');
  await expect(page.locator('#inv-content')).not.toBeChecked();
  expect(lookups.length).toBe(0);
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  const proof = page.locator('.inv-evidence');
  await expect(proof).toContainText('failure · exit 1');
  await expect(proof).toContainText('got 500ns, want 500ms');
  await expect(proof).toContainText('go test -run TestRetryDelay');
  await expect(proof.locator('details')).toHaveCount(2);
  await page.locator('#inv-rows button').nth(3).click();
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await expect(proof).toContainText('success');
  await expect(proof).toContainText('return 500');
  await expect(proof).not.toContainText('got 500ns');
  expect(lookups.length).toBe(2);
  expect(lookups[0].searchParams.get('id')).not.toEqual(lookups[1].searchParams.get('id'));
  expect(lookups[0].searchParams.get('call')).toEqual(lookups[1].searchParams.get('call'));
  for (const url of lookups) expect(url.href).not.toMatch(/call-01|TestRetryDelay|demo-claude-review/);
  await page.getByRole('button',{name:'Open session',exact:true}).click();
  await expect(page.locator('#detail-id')).toContainText('demo-claude-review');
  await page.locator('#inv-open').click();
  await expect(page.locator('#inv-rows [aria-pressed=true]')).toContainText('Read retry.go');
  await page.locator('#inv-rows button').last().click();
  await page.locator('#inv-detail summary').click();
  await expect(page.locator('#inv-detail')).toContainText('No fix has been verified.');
  await page.locator('#inv-clear').click();
  await expect(page.locator('#inv-workflow')).toBeHidden();
  await expect(page.locator('#inv-rows button')).toHaveCount(0);
});

test('duplicate sources or a changed file do not leave stale matches on screen', async ({workspace}) => {
  const {page,dir} = workspace;
  await page.locator('#inv-file').setInputFiles(workflow);
  await expect(page.locator('#inv-summary')).toContainText('6 of 6');
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await expect(page.locator('.inv-evidence')).toContainText('got 500ns');
  const source = join(dir,'codex/sessions/rollout-build.jsonl');
  const lines = (await readFile(source,'utf8')).trim().split('\n');
  await appendFile(source,lines[2] + '\n');
  await expect(page.locator('.inv-evidence')).not.toContainText('got 500ns');
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await expect(page.locator('.inv-evidence')).toContainText('repeated');
  await cp(source,join(dir,'codex/sessions/rollout-duplicate.jsonl'));
  await expect(page.locator('#inv-detail')).toContainText('Multiple sources match');
  await expect(page.getByRole('button',{name:'Inspect tool call'})).toHaveCount(0);
});

test('manually grouped sessions stay separate from automatic evidence, even with no export', async ({workspace}) => {
  const {page} = workspace;
  await page.locator('#inv-pin').click();
  await page.keyboard.press('Escape');
  await page.locator('#session-list button').last().click();
  await page.locator('#inv-open').click();
  await page.locator('#inv-pin').click();
  await expect(page.locator('.inv-chip')).toHaveCount(2);
  await expect(page.locator('#inv-workflow')).toBeHidden();
  await page.locator('#inv-pinned button').first().click();
  await expect(page.locator('#investigation')).not.toBeVisible();
  await page.locator('#inv-open').click();
  await page.locator('#inv-clear').click();
  await expect(page.locator('.inv-chip')).toHaveCount(0);
});

// Reuse both span IDs and native call IDs across traces. A third trace is
// absent, even though its linked span ID exists in both loaded traces.
async function openLinkedTraces(page) {
  const doc = JSON.parse(await readFile(workflow,'utf8'));
  const scope = doc.resourceSpans[0].scopeSpans[0];
  const [parent,failed,review,read] = scope.spans;
  scope.spans = [parent,failed,review,read];
  review.traceId = read.traceId = 'b'.repeat(32);
  delete review.parentSpanId;
  review.spanId = read.parentSpanId = parent.spanId;
  read.spanId = failed.spanId;
  failed.links = [
    {traceId:read.traceId, spanId:read.spanId},
    {traceId:'c'.repeat(32), spanId:read.spanId},
  ];
  await page.locator('#inv-file').setInputFiles({
    name:'linked.json', mimeType:'application/json', buffer:Buffer.from(JSON.stringify(doc)),
  });
  await expect(page.locator('#inv-trace')).toHaveValue(failed.traceId);
  return {failed,read,review};
}

test('recorded links navigate across traces and back without starting a native lookup', async ({workspace}) => {
  const {page} = workspace;
  const lookups = [];
  page.on('request', req => {
    if (new URL(req.url()).pathname === '/api/investigation') lookups.push(req.url());
  });
  await page.locator('#inv-content').check();
  const {failed,read,review} = await openLinkedTraces(page);
  const detail = page.locator('#inv-detail');
  const paths = detail.getByRole('region',{name:'Recorded relationships'});
  const current = page.locator('#inv-rows [aria-pressed=true]');
  await expect(current).toContainText(failed.name);
  await expect(detail).toContainText('Trace provider · openai');
  await expect(paths).toContainText('Linked span · Unavailable');
  const link = paths.getByRole('button',{name:/^Linked span · /});
  await expect(link).toHaveCount(1);
  await expect(link).toHaveAttribute('title',read.traceId + '/' + read.spanId);
  await expect(link).toContainText(read.name);
  await link.click();
  await expect(page.locator('#inv-trace')).toHaveValue(read.traceId);
  await expect(current).toContainText(read.name);
  await expect(detail).toContainText('Claude Code');
  await expect(detail).toContainText('Trace provider · anthropic');

  await paths.getByRole('button',{name:/^Parent · /}).click();
  await expect(current).toContainText(review.name);
  await paths.getByRole('button',{name:/^Child · /}).click();
  await expect(current).toContainText(read.name);
  expect(lookups).toHaveLength(0);
  await detail.getByRole('button',{name:'Inspect tool call'}).click();
  await expect(detail.locator('.inv-evidence')).toContainText('return 500');
  const back = paths.getByRole('button',{name:/^Linked from · /});
  await expect(back).toHaveAttribute('title',failed.traceId + '/' + failed.spanId);
  await back.click();
  await expect(page.locator('#inv-trace')).toHaveValue(failed.traceId);
  await expect(current).toContainText(failed.name);
  await expect(detail.locator('.inv-evidence')).not.toContainText('return 500');
  expect(lookups).toHaveLength(1);
});

test('cycles, conflicts and missing or excess links never choose a fallback span',async ({workspace}) => {
  const {page} = workspace;
  const doc = JSON.parse(await readFile(workflow,'utf8'));
  const scope = doc.resourceSpans[0].scopeSpans[0];
  const [parent,failed,conflict] = scope.spans;
  const {traceId,spanId} = failed;
  parent.parentSpanId = spanId;
  failed.parentSpanId = parent.spanId;
  failed.links = [{traceId,spanId},{traceId,spanId:conflict.spanId}];
  const other = {traceId:'d'.repeat(32),spanId:spanId, name:'omitted conflict'};
  const incoming = Array.from({length:26},(_,i) => ({
    traceId:other.traceId,spanId:(100+i).toString(16).padStart(16,'0'),
    links:[{traceId,spanId}]
  }));
  scope.spans = [parent,failed,conflict,{...conflict,name:other.name},other,...incoming];
  await page.locator('#inv-file').setInputFiles({
    name:'gaps.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(doc))
  });
  const detail = page.locator('#inv-detail');
  const paths = detail.getByRole('region',{name:'Recorded relationships'});
  await expect(paths).toContainText('Parent · Cycle detected');
  await expect(paths).toContainText('Linked span · Self-reference');
  await expect(paths).toContainText('Linked span · Unavailable');
  await expect(paths).toContainText('Linked from · 2 more omitted');
  await expect(paths.getByRole('button')).toHaveCount(24);
  await expect(paths.getByRole('button',{name:/^Linked from · /})).toHaveCount(24);
  await expect(detail).toContainText('Excluded from trace metrics · Unresolved parent');
});

test('a conflicting SDK callback is evidence of a gap, not a parent destination',async ({workspace}) => {
  const {page} = workspace;
  const doc = JSON.parse(await readFile(resolve('examples/openai-agents/fixture.json'),'utf8'));
  const root = doc.resourceSpans[0].scopeSpans[0].spans[0];
  delete root.startTimeUnixNano;
  delete root.endTimeUnixNano;
  for (const key of ['agentview.sdk.kind','gen_ai.operation.name','agentview.sdk.state']) {
    root.attributes.find(a => a.key === key).value.stringValue =
      key === 'agentview.sdk.state' ? 'conflict' : 'unsupported';
  }
  await page.locator('#inv-file').setInputFiles({
    name:'callbacks.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(doc))
  });
  const detail = page.locator('#inv-detail');
  const paths = detail.getByRole('region',{name:'Recorded relationships'});
  await expect(paths).toContainText('Parent · Conflicting SDK callbacks');
  await expect(paths.getByRole('button',{name:/^Parent/})).toHaveCount(0);
  await page.locator('#inv-rows button').filter({hasText:'unsupported'}).click();
  await expect(detail).toContainText('Conflicting callbacks. Parent and timing are unavailable.');
  await expect(detail).toContainText('Original SDK identifiers');
});

test.describe('metadata-only session observer',() => {
  test.use({includeContent:false});
  test('cross-trace navigation preserves metadata-only labels and lookup results', async ({workspace}) => {
    const {page} = workspace;
    const {failed,read} = await openLinkedTraces(page);
    const detail = page.locator('#inv-detail');
    const paths = detail.getByRole('region',{name:'Recorded relationships'});
    const panel = page.locator('#investigation');
    const privateText = /TestRetryDelay|retry\.go|got 500ns|return 500/;
    const link = paths.getByRole('button',{name:/^Linked span · /});
    await expect(link).toHaveAttribute('title',read.traceId + '/' + read.spanId);
    await expect(panel).not.toContainText(privateText);
    await link.click();
    await expect(page.locator('#inv-trace')).toHaveValue(read.traceId);
    await expect(detail).toContainText('Trace provider · anthropic');
    await detail.getByRole('button',{name:'Inspect tool call'}).click();
    await expect(detail.locator('.inv-evidence')).toContainText('Content hidden');
    await expect(panel).not.toContainText(privateText);
    await paths.getByRole('button',{name:/^Linked from · /}).click();
    await expect(page.locator('#inv-trace')).toHaveValue(failed.traceId);
    await expect(panel).not.toContainText(privateText);
  });

  test('local payloads stay hidden and a provider name cannot supply a missing source',async ({workspace}) => {
    const {page} = workspace;
    await expect(page.locator('#inv-content')).toBeDisabled();
    await page.locator('#inv-file').setInputFiles(workflow);
    await page.getByRole('button',{name:'Inspect tool call'}).click();
    await expect(page.locator('.inv-evidence')).toContainText('failure · exit 1');
    await expect(page.locator('.inv-evidence')).toContainText('Content hidden');
    await expect(page.locator('#investigation')).not.toContainText('TestRetryDelay');
    const doc = JSON.parse(await readFile(workflow,'utf8'));
    const call = doc.resourceSpans[0].scopeSpans[0].spans[1];
    call.attributes = call.attributes.filter(a => a.key !== 'agentview.source');
    await page.locator('#inv-file').setInputFiles({name:'other.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(doc))});
    await expect(page.locator('#inv-detail')).toContainText('Missing source name');
    await expect(page.locator('#inv-detail')).toContainText('No automatic session link');
    await expect(page.locator('#inv-detail').getByRole('button',{name:/^(Open session|Inspect tool call)$/})).toHaveCount(0);
    await page.keyboard.press('Escape');
    await page.locator('#theme-select').selectOption('dark');
    await page.locator('#inv-open').click();
    await page.setViewportSize({width:390,height:844});
    await expect.poll(() => page.locator('#investigation').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
  });
});

test('conflicting statuses stay visible and rejected imports do not replace selected evidence', async ({workspace}) => {
  const {page} = workspace;
  const doc = JSON.parse(await readFile(workflow,'utf8'));
  const call = doc.resourceSpans[0].scopeSpans[0].spans[1];
  call.status.code = 1;
  call.name = '<em>Recorded operation</em>';
  const file = page.locator('#inv-file');
  await page.locator('#inv-content').check();
  await file.setInputFiles({name:'conflict.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(doc))});
  await page.locator('#inv-rows button').nth(1).click();
  await expect(page.locator('#inv-detail h3')).toHaveText(call.name);
  await expect(page.locator('#inv-detail em')).toHaveCount(0);
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await expect(page.locator('.inv-evidence')).toContainText('disagree');
  await file.setInputFiles({name:'bad.json',mimeType:'application/json',buffer:Buffer.from('invalid private export')});
  await expect(page.locator('#inv-message')).toContainText('unchanged');
  await expect(page.locator('#inv-message')).not.toContainText('private export');
  await expect(page.locator('.inv-evidence')).toContainText('failure');
});

test('a late response cannot overwrite the next operation or a cleared investigation', async ({workspace}) => {
  const {page} = workspace;
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/api/investigation?*',async route => {
    await gate;
    await route.fulfill({json:{status:'missing',detail:'OUTDATED'}}).catch(() => {});
  });
  await page.locator('#inv-file').setInputFiles(workflow);
  const request = page.waitForRequest('**/api/investigation?*');
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await request;
  await page.locator('#inv-rows button').nth(3).click();
  release();
  await expect(page.locator('#inv-detail')).toContainText('Claude Code');
  await expect(page.locator('#inv-detail')).not.toContainText('OUTDATED');
  await page.locator('#inv-clear').click();
  await expect(page.locator('#inv-detail')).toBeEmpty();
});

test('other linked sessions can change while inspecting a stable source', async ({workspace}) => {
  const {page,dir} = workspace;
  await page.locator('#inv-file').setInputFiles(workflow);
  await page.locator('#inv-rows button').nth(3).click();
  const source = join(dir,'codex/sessions/rollout-build.jsonl');
  const lines = (await readFile(source,'utf8')).trim().split('\n');
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/api/investigation?*',async route => {
    await gate;
    await route.continue().catch(() => {});
  });
  const pending = page.waitForRequest('**/api/investigation?*');
  await page.getByRole('button',{name:'Inspect tool call'}).click();
  await pending;
  try {
    await appendFile(source,lines[2] + '\n');
    await page.waitForResponse(async response => {
      if (!response.url().endsWith('/api/sessions')) return false;
      const data = await response.json();
      return data.sessions.some(s => s.agent === 'codex' && s.live_count > 0);
    },{timeout:7000});
  } finally {
    release();
  }
  await expect(page.locator('.inv-evidence')).toContainText('return 500');
  await cp(source,join(dir,'codex/sessions/rollout-duplicate.jsonl'));
  await expect(page.locator('#inv-rows')).toContainText('Multiple sources match');
  await expect(page.locator('.inv-evidence')).toContainText('return 500');
});

test('compare two pinned sessions and inspect the first difference without claiming comparable usage', async ({workspace}) => {
  const {page} = workspace;
  await page.locator('#inv-pin').click();
  await page.keyboard.press('Escape');
  await page.locator('#session-list button').last().click();
  await page.locator('#inv-open').click();
  await page.locator('#inv-pin').click();
  const host = page.locator('#inv-compare');
  const compare = host.getByRole('button',{name:'Compare pins'});
  await compare.click();
  await expect(host).toContainText('Usage differences need distinct sources');
  await expect(host).toContainText('Step 1');
  const sources = host.locator('.cmp-grid > section');
  await expect(sources).toHaveCount(2);
  const codex = sources.filter({hasText:'demo-codex-build'});
  await codex.getByText(/at step 1/).click();
  await expect(codex).toContainText('go test');
  await expect(codex).toContainText('Paired result · failure');
  await expect(codex).toContainText('500ms');
  const claude = sources.filter({hasText:'demo-claude-review'});
  await claude.getByText(/at step 1/).click();
  await expect(claude).toContainText('retry.go');
  await expect(claude).toContainText('Paired result · success');
  await expect(host.locator('td:last-child')).toHaveText(Array(6).fill('—'));
  await page.setViewportSize({width:390,height:810});
  expect(await host.evaluate(e => e.scrollWidth <= e.clientWidth + 1)).toBeTruthy();
  await host.getByLabel('Right pinned session').selectOption('0');
  await expect(compare).toBeDisabled();
  await expect(sources).toHaveCount(0);
  await page.locator('#inv-clear').click();
  await expect(host).toBeEmpty();
});

test('Go checks show tool evidence, recorded edit boundaries and a repeat with no test files', async ({workspace}) => {
  const {page,dir} = workspace;
  await page.locator('#inv-pin').click();
  await page.keyboard.press('Escape');
  await page.locator('#session-list button').last().click();
  await page.locator('#inv-open').click();
  await page.locator('#inv-pin').click();
  const rows = [
    {type:'custom_tool_call',call_id:'patch',name:'apply_patch',input:'*** Begin Patch\n*** Update File: retry.go\n*** End Patch'},
    {type:'custom_tool_call_output',call_id:'patch',output:'{"metadata":{"exit_code":0}}'},
    {type:'function_call',call_id:'again',name:'exec_command',
      arguments:JSON.stringify({cmd:'go test -run TestRetryDelay ./...',workdir:'/demo/retry'})},
    {type:'function_call_output',call_id:'again',output:JSON.stringify({exit_code:0,output:'?   demo/pkg  [no test files]'})},
  ];
  await appendFile(join(dir,'codex/sessions/rollout-build.jsonl'),
    rows.map(payload => JSON.stringify({type:'response_item',payload})).join('\n') + '\n');
  const claude = [
    {type:'tool_use',id:'again',name:'Bash',input:{command:'go test ./...'}},
    {type:'tool_result',tool_use_id:'again',is_error:false,content:'ok   demo/pkg  (cached)'},
  ];
  await appendFile(join(dir,'claude/projects/review.jsonl'),claude.map((block,i) => {
    const role = i ? 'user' : 'assistant';
    return JSON.stringify({type:role,sessionId:'demo-claude-review',message:{role,content:[block]}});
  }).join('\n') + '\n');
  const host = page.locator('#inv-compare');
  await host.getByRole('button',{name:'Compare pins'}).click();
  await expect(host).toContainText('Workspace revisions and order across agents remain unknown');
  const build = host.locator('.cmp-grid > section').filter({hasText:'demo-codex-build'}).locator('.cmp-checks');
  await build.getByText('Go checks · 2').click();
  await expect(build).toContainText('failure · Process exit 1');
  await expect(build).toContainText('Name filter TestRetryDelay');
  await build.getByText(/Later edit request/).click();
  await expect(build).toContainText('Update File: retry.go');
  await build.getByText('Record provenance').first().click();
  await expect(build).toContainText('Call ID: patch');
  await build.getByText(/Same command after edit tool returned/).click();
  await expect(build).toContainText('demo/pkg');
  await build.getByRole('button',{name:'Next',exact:true}).first().click();
  await expect(build).toContainText('Attempt 2');
  await expect(build).toContainText('success · Process exit 0');
  await expect(build).toContainText('Package lines · no test files × 1');
  await expect(build).toContainText('Earlier edit request');
  const review = host.locator('.cmp-grid > section').filter({hasText:'demo-claude-review'}).locator('.cmp-checks');
  await review.getByText('Go checks · 1').click();
  await expect(review).toContainText('Native is_error=false');
  await expect(review).toContainText('Package lines · cached × 1');
  await expect(review).not.toContainText('Earlier edit request');
  await expect(review).not.toContainText('retry.go');
  await page.setViewportSize({width:390,height:810});
  expect(await host.evaluate(e => e.scrollWidth <= e.clientWidth + 1)).toBeTruthy();
});

test.describe('metadata-only comparison', () => {
  test.use({includeContent:false});
  test('unpinning either source cancels a comparison without retaining evidence', async ({workspace}) => {
    const {page} = workspace;
    await page.locator('#inv-pin').click();
    await page.keyboard.press('Escape');
    await page.locator('#session-list button').last().click();
    await page.locator('#inv-open').click();
    await page.locator('#inv-pin').click();
    const host = page.locator('#inv-compare');
    await host.getByText('Compare pins').click();
    await expect(host).toContainText('Step 1');
    await host.getByText(/at step 1/).first().click();
    await expect(host).toContainText('Content unavailable');
    await expect(host.locator('.cmp-checks')).toHaveText(Array(2).fill('Checks need --include-content.'));
    await expect(host).not.toContainText('retry.go');
    await expect(host).not.toContainText('go test');
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route('**/api/history?*',async route => { await gate; await route.abort().catch(() => {}); });
    const started = page.waitForRequest('**/api/history?*');
    await host.getByText('Refresh comparison').click();
    await started;
    await page.getByRole('button',{name:/Remove pin/}).first().click();
    release();
    await expect(host).toBeEmpty();
  });
});

test('a comparison refresh uses the latest inventory even without a trace import', async ({workspace}) => {
  const {page} = workspace;
  await page.locator('#inv-pin').click();
  await page.keyboard.press('Escape');
  await page.locator('#session-list button').last().click();
  await page.locator('#inv-open').click();
  await page.locator('#inv-pin').click();
  const host = page.locator('#inv-compare');
  await host.getByText('Compare pins').click();
  await expect(host).toContainText('Session comparison');
  const changed = 'latest-model-name';
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch();
    const json = await response.json();
    for (const s of json.sessions) s.context = {...s.context,model:changed};
    await route.fulfill({response,json});
  });
  await page.waitForResponse(async response => response.url().endsWith('/api/sessions') &&
    (await response.json()).sessions.every(s => s.context.model === changed));
  await expect(host).not.toContainText(changed);
  await host.getByText('Refresh comparison').click();
  await expect(host.locator('.cmp-grid > section').filter({hasText:changed})).toHaveCount(2);
});
