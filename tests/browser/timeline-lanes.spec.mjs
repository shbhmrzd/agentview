import {readFile} from 'node:fs/promises';
import {expect,test} from './verification-server.mjs';

test('agent lanes load on demand, replay one step and restore the single read', async ({page,dashboard}) => {
  const files = {};
  for (const name of ['rollout-main.jsonl','rollout-reviewer.jsonl']) {
    const data = await readFile('testdata/debugging-demo/'+name,'utf8');
    files[name] = data.trim().split('\n').map(row => JSON.parse(row));
  }
  await dashboard(files);
  await page.locator('#agents-tab').click();
  await page.locator('.replay-open').first().click();
  const replay = page.locator('#av-replay');
  const open = replay.getByRole('button',{name:'Multi-agent timeline'});
  await open.click();
  const panel = replay.locator('#agent-timeline');
  await expect(panel.locator('.tl-lane')).toHaveCount(2);
  await expect(panel.locator('.tl-inspector')).toContainText('TestTotalWithDiscount');
  await panel.getByText('Start timeline').click();
  await expect(panel.locator('.tl-event')).toHaveCount(1);
  await expect(panel).not.toContainText('The reviewer reports');
  await panel.getByRole('slider').press('End');
  await expect(panel.locator('.tl-lane')).toHaveCount(2);
  await panel.getByText('Single transcript').click();
  await expect(open).toBeFocused();
  await expect(replay.locator('.rp-list')).toBeVisible();
});
