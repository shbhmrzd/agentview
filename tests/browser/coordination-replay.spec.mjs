import {test,expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {resolve} from 'node:path';

for (const capture of [true,false]) {
  test('replay a Codex launch and inspect its later reply, content=' + capture, async ({page}) => {
    const args = ['serve','--agent','codex','--dir',resolve('testdata/debugging-demo'),'--listen','127.0.0.1:0'];
    if (capture) args.push('--include-content');
    const server = spawn(resolve('bin/agentview'),args,{stdio:['ignore','pipe','pipe']});
    server.stderr.resume();
    try {
      const [line] = await once(server.stdout,'data');
      await page.goto(String(line).match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]+/)[0]);
      await page.locator('#tour-skip').click();
      await page.locator('#window').selectOption('all');
      await page.locator('#session-list button').first().click();
      await page.locator('#agents-tab').click();
      await page.locator('.replay-open').first().click();
      const box = page.locator('#av-replay');
      const rows = box.locator('.rp-list button');
      await expect(box).toContainText('Launch receipt');
      await expect(box).toContainText('Recorded agent message');
      await box.getByText('Start replay').click();
      await expect(rows).toHaveCount(1);
      await expect(box).not.toContainText('Launch receipt');
      await expect(box).not.toContainText('The reviewer reports');
      const slider = box.getByRole('slider');
      await slider.press('ArrowRight');
      await expect(rows).toHaveCount(2);
      await slider.press('End');
      await rows.filter({hasText:'Launch receipt'}).click();
      const detail = box.locator('.rp-detail');
      await expect(detail).toContainText('does not establish a completed return');
      await expect(detail.getByText(/Open child/)).toBeVisible();
      await detail.getByText(/Request ·/).click();
      await expect(detail).toContainText('Launch request');
      if (capture) await expect(detail).toContainText('Inspect the supplied discount');
      else {
        await expect(box).not.toContainText('Inspect the supplied discount');
        await expect(detail).toContainText('Content unavailable');
      }
      await detail.getByText(/Result ·/).click();
      await page.setViewportSize({width:390,height:840});
      expect(await box.evaluate(el => el.scrollWidth <= el.clientWidth+1)).toBe(true);
      await detail.getByText(/Open child/).click();
      await expect(box).toBeHidden();
      await expect(page.locator('#history-tab')).toHaveClass(/active/);
    } finally {
      if (server.pid && server.exitCode === null && server.signalCode === null) {
        const stopped = once(server,'exit');
        server.kill('SIGTERM');
        await stopped;
      }
    }
  });
}
