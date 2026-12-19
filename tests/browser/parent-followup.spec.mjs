import {test, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {mkdtemp, writeFile, appendFile, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

let root, server;
const line = payload => JSON.stringify({type:'response_item', payload})+'\n';
const message = content => line({type:'message', role:'assistant', content});
const returned = (author, content) => line({type:'agent_message', author, recipient:'parent', content});
const answer = 'Review evidence: '+ 'long answer '.repeat(150) + 'END_OF_CHILD_ANSWER';

test.beforeEach(async ({page}) => {
  root = await mkdtemp(join(tmpdir(), 'agentview-followup-'));
  const parent = JSON.stringify({type:'session_meta', payload:{id:'parent', cwd:'/demo/followup'}})+'\n';
  const child = JSON.stringify({type:'session_meta', payload:{id:'child', parent_thread_id:'parent', agent_path:'/root/reviewer', cwd:'/demo/followup'}})+'\n';
  await writeFile(join(root, 'rollout-parent.jsonl'), parent +
    message('Earlier parent response is not the follow-up') +
    Array.from({length:5200}, () => message('unrelated old history')).join('') +
    returned('sibling', answer) + message('WRONG_CHILD_FOLLOWUP') +
    returned('child', answer) +
    line({type:'function_call', call_id:'fix', name:'exec_command', arguments:'{"cmd":"APPLY_REVIEW_FIX"}'}) +
    line({type:'function_call_output', call_id:'fix', output:'{"exit_code":0,"output":"FIX_RECORDED"}'}) +
    message('PARENT_FOLLOWUP: I applied the suggested correction.') +
    message('OUTSIDE_THREE_RECORD_WINDOW') +
    returned('child', answer) + message('SECOND_MATCH: the same answer was returned again.'));
  await writeFile(join(root, 'rollout-child.jsonl'), child + message('A result that was never returned') + message(answer));
  server = spawn(resolve('bin/agentview'), ['serve','--agent','codex','--dir',root,'--include-content','--poll','100ms','--listen','127.0.0.1:0'], {stdio:['ignore','pipe','pipe']});
  const url = await new Promise((resolveURL, reject) => {
    let output = '';
    const timer = setTimeout(() => reject(new Error('Observer startup timeout')), 10000);
    server.once('error', error => {clearTimeout(timer); reject(error);});
    server.stdout.on('data', data => {
      output += data;
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);
      if (match) {clearTimeout(timer); resolveURL(match[0]);}
    });
    server.stderr.resume();
  });
  await page.goto(url);
  await page.locator('#tour-skip').click();
  await page.locator('#window').selectOption('all');
  await page.locator('#session-list button').first().click();
  await page.locator('#agents-tab').click();
});

test.afterEach(async () => {
  if (server && server.exitCode === null && server.signalCode === null) {
    await new Promise(resolveExit => {server.once('exit', resolveExit); server.kill('SIGTERM');});
  }
  if (root) await rm(root, {recursive:true, force:true});
});

test('child preview jumps to exact parent return and tool-first continuation beyond live history', async ({page}, testInfo) => {
  const child = page.locator('.tree-node').filter({has:page.locator(':scope > summary .tree-identity', {hasText:/^child$/})});
  await child.locator(':scope > summary').click();
  await child.getByRole('button', {name:'Find parent follow-up', exact:true}).click();
  await expect(page.locator('.parent-followup')).toContainText('not proof the parent used');
  await expect(page.locator('#timeline')).toContainText('PARENT_FOLLOWUP:');
  await expect(page.locator('#timeline')).toContainText('SECOND_MATCH:');
  await expect(page.locator('#timeline')).not.toContainText('WRONG_CHILD_FOLLOWUP');
  await expect(page.locator('#timeline')).not.toContainText('Earlier parent response');
  await expect(page.locator('#timeline')).not.toContainText('OUTSIDE_THREE_RECORD_WINDOW');
  await expect(page.getByText('Matching child answer recorded in parent source', {exact:true})).toHaveCount(2);
  await expect(page.locator('#view-note')).toContainText('Session search');
  const call = page.locator('details.tool[data-kind="tool.requested"]');
  await call.locator(':scope > summary').click();
  await expect(call).toContainText('APPLY_REVIEW_FIX');
  const childReturn = page.locator('.child-return').first();
  await childReturn.locator(':scope > summary').click();
  await expect(childReturn.locator(':scope > pre')).toHaveText(answer);
  await expect(childReturn.locator('.provenance')).toContainText('rollout-parent.jsonl');
  await childReturn.locator(':scope > summary').click();
  await page.screenshot({path:testInfo.outputPath('parent-followup.png')});
  await page.getByRole('button', {name:'Back to child answer', exact:true}).click();
  await expect(page.locator('.event-content')).toHaveText(answer);
  await expect(page.locator('#timeline')).not.toContainText('A result that was never returned');
  await page.getByRole('button', {name:'Find parent follow-up', exact:true}).click();
  await expect(page.locator('#timeline')).toContainText('PARENT_FOLLOWUP:');
});

test('missing child return gives a coverage explanation and a way back', async ({page}) => {
  const child = page.locator('.tree-node').filter({has:page.locator(':scope > summary .tree-identity', {hasText:/^child$/})});
  await expect(child.locator(':scope > summary .tree-evidence')).toContainText('Spawn evidence unavailable');
  await child.locator(':scope > summary').click();
  await expect(child.locator('.tree-delegation')).toHaveCount(0);
  await child.getByRole('button', {name:'Open trace →', exact:true}).click();
  const reply = page.locator('article.assistant').filter({hasText:'A result that was never returned'});
  await reply.getByRole('button', {name:'Find parent follow-up', exact:true}).click();
  await expect(page.locator('#timeline')).toContainText('an empty completed search does not prove the parent ignored');
  await expect(page.locator('#timeline article')).toHaveCount(0);
  await page.getByRole('button', {name:'Back to child answer', exact:true}).click();
  await expect(page.locator('.event-content')).toHaveText('A result that was never returned');
});

test('native final-answer envelope links from a filtered child source without root path metadata', async ({page}) => {
  const nativeAnswer = 'Native-shaped child answer with exact whitespace.\nSecond line.';
  const nativeReturn = 'Message Type: FINAL_ANSWER\nTask name: /root\nSender: /root/reviewer\nPayload:\n' + nativeAnswer;
  await appendFile(join(root, 'rollout-child.jsonl'), message(nativeAnswer));
  await appendFile(join(root, 'rollout-parent.jsonl'), line({type:'agent_message', author:'/root/reviewer', recipient:'/root', content:[{type:'input_text', text:nativeReturn}]}) + message('NATIVE_PARENT_FOLLOWUP'));
  await page.locator('#inventory-view').selectOption('sources');
  await page.locator('#search').fill('child');
  await expect(page.locator('#session-list button')).toHaveCount(1);
  await page.locator('#session-list button').click();
  const reply = page.locator('article.assistant').filter({hasText:nativeAnswer});
  await expect(reply).toHaveCount(1);
  await reply.getByRole('button', {name:'Find parent follow-up', exact:true}).click();
  await expect(page.locator('#detail-id')).toHaveText('parent');
  await expect(page.locator('#search')).toHaveValue('');
  await expect(page.locator('.child-return')).toHaveCount(1);
  await page.locator('.child-return > summary').click();
  await expect(page.locator('.child-return > pre')).toHaveText(nativeReturn);
  await expect(page.locator('.event-content')).toHaveText('NATIVE_PARENT_FOLLOWUP');
  await page.getByRole('button', {name:'Back to child answer', exact:true}).click();
  await expect(page.locator('.event-content')).toHaveText(nativeAnswer);
});
