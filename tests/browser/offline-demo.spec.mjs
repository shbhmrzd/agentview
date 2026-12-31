import {expect, test} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {mkdir, mkdtemp, readdir, rm, stat, writeFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {createInterface} from 'node:readline';

test('installed demo follows a failed test to the reviewer and back without opening personal sessions', async ({page}) => {
  const home = await mkdtemp(join(tmpdir(), 'agentview-example-'));
  const tmp = join(home, 'tmp');
  const sessions = join(home, 'sessions');
  await mkdir(tmp);
  await mkdir(sessions);
  await writeFile(join(sessions, 'rollout-personal.jsonl'),
    '{"type":"session_meta","payload":{"id":"not-in-demo","cwd":"/personal"}}\n');
  const server = spawn(resolve('bin/agentview'), ['serve', '--demo'], {
    cwd:home, env:{...process.env, HOME:home, CODEX_HOME:home, CLAUDE_CONFIG_DIR:home, COPILOT_HOME:home, TMPDIR:tmp},
    stdio:['ignore','pipe','pipe']
  });
  server.stderr.resume();
  try {
    const lines = createInterface({input:server.stdout});
    const [line] = await once(lines, 'line', {signal:AbortSignal.timeout(10000)});
    const url = new URL(line.replace('AgentView dashboard: ', ''));
    expect(url.hostname).toBe('127.0.0.1');
    const external = [];
    await page.route('**/*', route => {
      if (new URL(route.request().url()).origin === url.origin) return route.continue();
      external.push(route.request().url());
      return route.abort();
    });
    const endpoint = url.origin + '/api/sessions';
    expect((await page.request.get(endpoint)).ok()).toBe(false);
    await page.goto(url.href);
    await expect(page.locator('#connection')).toContainText('Synthetic demo');
    await expect(page.locator('#window')).toHaveValue('all');
    await expect(page.locator('#session-list button')).toHaveCount(1);
    await expect(page.locator('#session-list')).toContainText('Investigate the failing discount test');
    const headers = {Authorization:'Bearer ' + new URLSearchParams(url.hash.slice(1)).get('token')};
    const inventory = async () => (await page.request.get(endpoint, {headers})).json();
    await expect.poll(async () => (await inventory()).sessions.map(s => s.session_id).sort())
      .toEqual(['demo-main', 'demo-pricing-review']);
    const snapshot = await inventory();
    expect(snapshot.demo).toBe(true);
    expect(snapshot.roots).toHaveLength(1);
    expect(snapshot.include_content).toBe(true);
    const [dir] = await readdir(tmp);
    expect((await stat(join(tmp, dir))).mode & 0o077).toBe(0);
    expect((await readdir(join(tmp, dir))).sort()).toEqual(['rollout-main.jsonl', 'rollout-reviewer.jsonl']);
    await page.locator('#session-list button').click();
    await expect(page.locator('#copy-resume')).toBeHidden();
    await page.locator('#history-tab').click();
    const failure = page.locator('#timeline details.tool-result').first();
    await failure.locator(':scope > summary').click();
    await expect(failure).toContainText('got 900 cents, want 800 cents');
    await expect(failure.locator('.paired-request')).toContainText('go test ./...');
    await page.locator('#agents-tab').click();
    const worker = page.locator('.agent-tree .tree-children .tree-node');
    await expect(worker.locator(':scope > summary')).toContainText('Spawn linked');
    if (await worker.getAttribute('open') === null) await worker.locator(':scope > summary').click();
    await expect(worker).toContainText('The fixture supplies a 10% discount');
    await worker.getByRole('button', {name:'Find parent follow-up', exact:true}).click();
    await expect(page.locator('#timeline')).toContainText('No corrected run is recorded');
    expect(external).toEqual([]);
  } finally {
    if (server.pid && server.exitCode === null && server.signalCode === null) {
      const exited = once(server, 'exit');
      server.kill('SIGTERM');
      await exited;
    }
    const remaining = await readdir(tmp);
    await rm(home, {recursive:true, force:true});
    expect(remaining).toEqual([]);
  }
});
