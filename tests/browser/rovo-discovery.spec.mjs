import {test, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {mkdir, writeFile} from 'node:fs/promises';
import {join, resolve} from 'node:path';

test('one Rovo provider watches both folders and preserves independent same-ID snapshots', async ({page}, info) => {
  const home = info.outputPath('home');
  async function save(folder, text) {
    const dir = join(home, folder, 'sessions', 'shared');
    await mkdir(dir, {recursive:true});
    await writeFile(join(dir, 'session_context.json'), JSON.stringify({
      id:'shared', message_history:text ? [{kind:'response',parts:[{part_kind:'text',content:text}]}] : [],
    }));
  }
  await save('.rovo','Current snapshot');
  const server = spawn(resolve('bin/agentview'),
    ['serve','--agent','rovo','--include-content','--listen','127.0.0.1:0','--poll','100ms'],
    {env:{...process.env, HOME:home}, stdio:['ignore','pipe','pipe']});
  server.stderr.resume();
  try {
    const [banner] = await once(server.stdout,'data');
    await page.goto(String(banner).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0]);
    await page.locator('#tour-skip').click();
    const provider = page.locator('#sources [data-provider="rovo"]');
    const rows = page.locator('#session-list button');
    await expect(provider).toHaveCount(1);
    await provider.click();
    await expect(page.locator('#sources .missing')).toHaveText('.rovodev · not found');
    await expect(page.locator('#timeline')).toContainText('Current snapshot');
    await save('.rovodev','Legacy snapshot');
    await expect(page.locator('#sources .watching')).toHaveCount(2);
    await expect(provider.locator('b')).toHaveText('1');
    await expect(rows).toHaveCount(1);
    await expect(rows).toContainText('2 sources');
    const copies = page.locator('#agent-family');
    for (const [folder, text] of [['.rovodev','Legacy snapshot'],['.rovo','Current snapshot']]) {
      const button = copies.getByRole('button',{name:folder,exact:true});
      await button.click();
      await expect(button).toHaveAttribute('aria-pressed','true');
      await expect(page.locator('#detail-id')).toHaveText('shared');
      await expect(page.locator('#detail-path')).toContainText(folder + '/sessions/shared/');
      await expect(page.locator('#timeline')).toContainText(text);
    }
    await page.locator('#inventory-view').selectOption('sources');
    await expect(provider.locator('b')).toHaveText('2');
    await expect(rows).toHaveCount(2);
    await rows.filter({hasText:'.rovodev'}).click();
    await expect(page.locator('#timeline')).toContainText('Legacy snapshot');
    await save('.rovodev','');
    await expect(page.locator('#detail-status')).toHaveText('Snapshot changed');
    await page.locator('#inventory-view').selectOption('conversations');
    await copies.getByRole('button',{name:'.rovodev',exact:true}).click();
    await expect(page.locator('#timeline')).toContainText('No displayable events on this page');
    await copies.getByRole('button',{name:'.rovo',exact:true}).click();
    await expect(page.locator('#timeline')).toContainText('Current snapshot');
    await page.locator('#diagnostics-button').click();
    const roots = page.locator('#diagnostic-body .diagnostic-root');
    await expect(roots).toHaveCount(2);
    for (const folder of ['.rovo','.rovodev'])
      await expect(roots.filter({hasText:folder + '/sessions'})).toHaveCount(1);
  } finally {
    if (server.pid && server.exitCode === null && server.signalCode === null) {
      const exit = once(server,'exit');
      server.kill('SIGTERM');
      await exit;
    }
  }
});
