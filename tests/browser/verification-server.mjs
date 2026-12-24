import {test as base, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {mkdir, writeFile} from 'node:fs/promises';
import {dirname, join, resolve} from 'node:path';

export {expect};
export const lines = rows => rows.map(row => JSON.stringify(row) + '\n').join('');

export const test = base.extend({
  dashboard:async ({page}, use, info) => {
    const dir = info.outputPath('sessions');
    await mkdir(dir, {recursive:true});
    let server;
    try {
      await use(async (files, content = true, agent = 'codex', startNormally = true) => {
        for (const [name, rows] of Object.entries(files)) {
          await mkdir(dirname(join(dir,name)), {recursive:true});
          await writeFile(join(dir, name), lines(rows));
        }
        const args = ['serve','--agent',agent,'--dir',dir,'--listen','127.0.0.1:0','--poll','100ms'];
        if (content) args.push('--include-content');
        server = spawn(resolve('bin/agentview'), args, {stdio:['ignore','pipe','pipe']});
        server.stderr.resume();
        const [banner] = await once(server.stdout, 'data');
        await page.goto(String(banner).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0]);
        if (!startNormally) return dir;
        await page.locator('#tour-skip').click();
        await page.locator('#window').selectOption('all');
        return dir;
      });
    } finally {
      if (server?.pid && server.exitCode === null && server.signalCode === null) {
        const exited = once(server, 'exit');
        server.kill('SIGTERM');
        await exited;
      }
    }
  },
});
