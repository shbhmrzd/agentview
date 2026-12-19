import {expect, test as base} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {resolve} from 'node:path';

export {expect};

function traceURL(server) {
  return new Promise((ready, reject) => {
    let output = '';
    const timeout = setTimeout(() => reject(new Error('Trace server startup timed out')), 10000);
    server.once('error', error => { clearTimeout(timeout); reject(error); });
    server.once('exit', code => {
      clearTimeout(timeout);
      reject(new Error('Trace server exited with code ' + code));
    });
    server.stdout.on('data', data => {
      output += data;
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/traces\.html/);
      if (match) { clearTimeout(timeout); ready(match[0]); }
    });
  });
}

export const test = base.extend({
  explorer: async ({page}, use) => {
    const server = spawn(resolve('bin/agentview'), ['serve', '--traces-only', '--listen', '127.0.0.1:0'],
      {stdio: ['ignore', 'pipe', 'pipe']});
    server.stderr.resume();
    try {
      await page.goto(await traceURL(server));
      await use(page);
    } finally {
      if (server.pid && server.exitCode === null && server.signalCode === null) {
        const exited = once(server, 'exit');
        server.kill('SIGTERM');
        await exited;
      }
    }
  },
});
