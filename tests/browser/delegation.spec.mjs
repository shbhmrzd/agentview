import {test, expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {resolve} from 'node:path';

let server;
async function openDemo(page, includeContent) {
  const args = ['serve', '--agent', 'codex', '--dir', resolve('testdata/debugging-demo'), '--listen', '127.0.0.1:0'];
  if (includeContent) args.push('--include-content');
  server = spawn(resolve('bin/agentview'), args, {stdio: ['ignore', 'pipe', 'pipe']});
  server.stderr.resume();
  const url = await new Promise((resolveURL, reject) => {
    let output = '';
    const timeout = setTimeout(() => reject(new Error('Demo startup timed out')), 10000);
    server.once('error', err => { clearTimeout(timeout); reject(err); });
    server.once('exit', code => { clearTimeout(timeout); reject(new Error('Demo exited with code ' + code)); });
    server.stdout.on('data', data => {
      output += data;
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);
      if (match) { clearTimeout(timeout); resolveURL(match[0]); }
    });
  });
  await page.goto(url);
  await page.locator('#tour-skip').click();
  await page.locator('#window').selectOption('all');
  await page.locator('#session-list button').first().click();
  await page.locator('#agents-tab').click();
  const main = page.locator('.agent-tree > .tree-branch > .tree-node');
  const reviewer = main.locator('.tree-children .tree-node');
  await expect(main.locator(':scope > summary .tree-evidence')).toContainText('2 tool calls');
  await expect(main.locator(':scope > summary .tree-evidence')).toContainText('1 failed tool result');
  const summary = reviewer.locator(':scope > summary');
  await expect(summary.locator('.tree-identity')).toHaveText('demo-pricing-review');
  await expect(summary.locator('.tree-evidence')).toContainText('1 tool call');
  await expect(summary.locator('.tree-evidence')).toContainText('1 result');
  await expect(summary.locator('.tree-evidence')).toContainText('Spawn linked');
  if (await reviewer.getAttribute('open') === null) await summary.click();
  const delegation = reviewer.locator(':scope > .tree-body > .tree-delegation');
  await delegation.locator(':scope > summary').click();
  return {reviewer, delegation};
}

test.afterEach(async () => {
  if (server && server.exitCode === null && server.signalCode === null) {
    await new Promise(done => { server.once('exit', done); server.kill('SIGTERM'); });
  }
});

test('delegation separates the launch receipt from the child reply and opens only its tools', async ({page}, testInfo) => {
  await page.setViewportSize({width: 1600, height: 1390});
  const {reviewer, delegation} = await openDemo(page, true);
  await expect(reviewer.locator(':scope > summary')).toContainText('Spawn instructions');
  const payload = delegation.locator('.paired-request > pre');
  const receipt = delegation.locator('.spawn-receipt');
  await expect(payload).toContainText('Inspect the supplied discount and report your evidence');
  await expect(receipt).toContainText('/root/pricing_review');
  await expect(receipt).not.toContainText('The fixture supplies a 10% discount');
  await expect(reviewer.locator(':scope > summary')).toContainText('The fixture supplies a 10% discount');
  for (const theme of ['light', 'dark']) {
    await page.locator('#theme-select').selectOption(theme);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    await expect(payload).toBeVisible();
    await expect(receipt).toBeVisible();
    await page.screenshot({path: testInfo.outputPath('delegation-' + theme + '.png')});
  }

  await page.setViewportSize({width: 390, height: 844});
  await delegation.scrollIntoViewIfNeeded();
  await expect(payload).toBeVisible();
  await expect(receipt).toBeVisible();
  await expect.poll(() => delegation.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  await page.screenshot({path: testInfo.outputPath('delegation-narrow.png')});
  await reviewer.getByRole('button', {name: 'View tools', exact: true}).click();
  await expect(page.locator('#detail-id')).toHaveText('demo-pricing-review');
  await expect(page.locator('#view-note')).toContainText('Session search');
  await expect(page.locator('#event-type')).toHaveValue('tool.');
  const result = page.locator('#timeline details.tool[data-kind="tool.result"]');
  await expect(result).toHaveCount(1);
  await result.locator(':scope > summary').click();
  await expect(result.locator(':scope > pre')).toContainText('got := total(1000, 0.10)');
  await expect(result.locator('.paired-request')).toContainText("sed -n '18,25p' total_test.go");
  await expect(page.locator('#timeline')).not.toContainText('go test ./...');
});

test('metadata-only delegation exposes counts while keeping request and receipt content hidden', async ({page}) => {
  const {delegation} = await openDemo(page, false);
  await expect(delegation.locator('.paired-request > pre')).toHaveText('Content hidden');
  await expect(delegation.locator('.spawn-receipt')).toHaveText('Content hidden');
  await expect(page.locator('.agent-tree')).not.toContainText('TestTotalWithDiscount');
  await expect(page.locator('.agent-tree')).not.toContainText('The fixture supplies a 10% discount');
});
