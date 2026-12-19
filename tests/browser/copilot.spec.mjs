import {test,expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {mkdtemp,writeFile,appendFile,readFile,mkdir,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';

let server, root, log;
const line = (agentId,content) => JSON.stringify({type:'assistant.message',agentId,data:{content}}) + '\n';
async function open(page,content) {
  root = await mkdtemp(join(tmpdir(),'agentview-copilot-'));
  const folder = join(root,'copilot-interleaved');
  await mkdir(folder);
  log = join(folder,'events.jsonl');
  const fixture = await readFile('testdata/copilot-interleaved.synthetic.jsonl','utf8');
  await writeFile(log, fixture);
  await mkdir(join(root,'mismatch'));
  await writeFile(join(root,'mismatch','events.jsonl'),fixture.replaceAll('SYNTHETIC_','PRIVATE_LOOKALIKE_'));
  const args = ['serve','--agent','copilot','--dir',root,'--poll','100ms','--listen','127.0.0.1:0'];
  if (content) args.push('--include-content');
  server = spawn(resolve('bin/agentview'),args,{stdio:['ignore','pipe','pipe']});
  server.stderr.resume();
  const url = await new Promise((ready,reject) => {
    let output = '';
    const timer = setTimeout(() => reject(new Error('Dashboard startup timeout')),10000);
    server.once('error',err => { clearTimeout(timer); reject(err); });
    server.once('exit',code => { clearTimeout(timer); reject(new Error('Dashboard exited ' + code)); });
    server.stdout.on('data',data => {
      output += data;
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);
      if (match) {clearTimeout(timer);ready(match[0]);}
    });
  });
  await page.goto(url);
  await page.locator('#tour-skip').click();
  await page.locator('#window').selectOption('all');
  await expect(page.locator('#session-list button')).toHaveCount(1);
  await expect(page.locator('#detail-provider')).toHaveText('COPILOT CLI');
  await expect(page.locator('#agent-family')).toContainText('child-1');
}

test.afterEach(async() => {
  if (server?.pid && server.exitCode === null && server.signalCode === null) {
    const done = once(server,'exit');
    server.kill('SIGTERM');
    await done;
  }
  if (root) await rm(root,{recursive:true,force:true});
});

test('Copilot isolates same-ID calls across participants and links to only their own replies',async({page}) => {
  await open(page,true);
  const pane = page.locator('#timeline');
  const lanes = page.locator('#agent-family');
  await expect(page.locator('#sources')).toContainText('1 unsupported');
  await expect(page.locator('#agents-tab')).toBeHidden();
  await expect(page.locator('#work-open')).toBeHidden();
  await expect(pane).toContainText('Delegation completed');
  await expect(pane).not.toContainText('PRIVATE_LOOKALIKE_');
  await expect(page.locator('body')).not.toContainText('OMITTED_');
  await lanes.getByRole('button',{name:'Agent · child-1'}).press('Enter');
  await expect(pane).toContainText('SYNTHETIC_CHILD');
  await expect(pane).not.toContainText('SYNTHETIC_ROOT');
  await expect(pane).not.toContainText('SYNTHETIC_UNRELATED');
  await expect(pane.locator('.tool-started')).toContainText('Tool execution started');
  const result = pane.locator('details.tool-result');
  await expect(result).toHaveCount(1);
  await result.locator(':scope > summary').click();
  await expect(result).toContainText('SYNTHETIC_FAILURE');
  await expect(result.locator('.paired-request')).toContainText('SYNTHETIC_PATH');
  await result.getByRole('button',{name:'Find following reply'}).click();
  await expect(pane.locator('details.tool')).toHaveCount(0);
  await expect(pane.locator('.event-content')).toHaveText(['SYNTHETIC_CHILD']);
  await pane.getByRole('button',{name:'Find result same'}).click();
  await expect(result).toHaveCount(1);
  await expect(result).toContainText('SYNTHETIC_FAILURE');
  await lanes.getByRole('button',{name:'Main / session'}).click();
  await expect(pane).toContainText('SYNTHETIC_ROOT');
  await expect(pane).not.toContainText('SYNTHETIC_CHILD');
  await expect(result.locator('.paired-request')).toContainText('SYNTHETIC_TASK');
  await result.locator(':scope > summary').click();
  await result.getByRole('button',{name:'Find following reply'}).click();
  await expect(pane.locator('.event-content')).toHaveText(['SYNTHETIC_ROOT']);
});

test('metadata-only Copilot lanes survive live updates and never project a mismatched replacement',async({page}) => {
  await open(page,false);
  const pane = page.locator('#timeline');
  await expect(pane.locator('details.tool-result')).toHaveCount(2);
  await expect(page.locator('body')).not.toContainText('SYNTHETIC_');
  await page.locator('#live-tab').click();
  await page.locator('#agent-family').getByRole('button',{name:'Agent · child-1'}).click();
  await appendFile(log,line('child-1','PRIVATE_CHILD') + line(undefined,'PRIVATE_MAIN'));
  await expect(pane.locator('.event-content')).toHaveCount(1);
  await expect(pane).toContainText('Agent · child-1');
  await expect(pane).not.toContainText('PRIVATE');
  await page.locator('#agent-family').getByRole('button',{name:'All participants'}).click();
  await expect(pane.locator('.event-content')).toHaveCount(2);
  await page.locator('#history-tab').click();
  await expect(pane.locator('details.tool-result')).toHaveCount(2);
  await writeFile(log,JSON.stringify({type:'session.start',data:{sessionId:'different'}})+'\n'+line('unverified-id','PRIVATE'));
  await expect(page.locator('#detail-status')).toHaveText('Source unavailable');
  await page.locator('#refresh-history').click();
  await expect(page.locator('#timeline [role="alert"]')).toBeVisible();
  await expect(page.locator('body')).not.toContainText('unverified-id');
});
