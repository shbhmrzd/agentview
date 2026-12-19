import {test, expect} from './trace-server.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';

const notebook = page => page.locator('#details .assessments');
const start = async page => {
  const panel = notebook(page);
  await panel.locator('summary').click();
  return panel;
};
const upload = async (page, spans, include = true) => {
  if (include) await page.locator('#with-content').check();
  const data = JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]});
  await page.locator('#trace-file').setInputFiles({name:'local.json', mimeType:'application/json', buffer:Buffer.from(data)});
  await expect(page.locator('#mode')).toContainText(include ? 'Content enabled' : 'Metadata only');
};
const save = panel => panel.getByRole('button', {name:'Save assessment'}).click();
async function grade(panel) {
  await panel.getByLabel('Task ID').fill('discount');
  await panel.getByLabel('Rubric version').fill('review-v1');
  await panel.getByRole('textbox', {name:'Criterion', exact:true}).fill('Name the expected discount');
  await panel.getByRole('combobox', {name:'Judge', exact:true}).selectOption('contains');
  await panel.getByLabel('Expected answer').fill('expects 20%');
  await save(panel);
}

test('the notebook links to evidence, distinguishes exclusions and keeps reviews out of exports', async ({explorer:page}) => {
  const sent = [];
  page.on('request', request => sent.push(request.url()));
  await page.locator('#spans button').last().click();
  const panel = await start(page);
  await expect(panel).toContainText('0/3 graded · Pass rate unavailable');
  await grade(panel);
  await expect(panel.getByRole('status')).toContainText('Supported');
  await expect(panel).toContainText('1/3 graded · 1/1 passed (100.0%)');
  await panel.locator('.refs button').first().click();
  await expect(page.locator('#details h3')).toHaveText('Plan investigation');
  await panel.getByRole('combobox', {name:'Judge', exact:true}).selectOption('exclude');
  await panel.getByLabel('Exclusion reason').fill('Planning only');
  await save(panel);
  await expect(panel).toContainText('1/2 graded');
  await expect(panel).toContainText('1 excluded');
  await panel.locator('.refs button').last().click();
  await expect(panel.getByLabel('Rubric version')).toHaveValue('review-v1');
  await page.locator('#preview-branch').click();
  await expect(page.locator('#branch-json')).not.toContainText('review-v1');
  await expect(page.locator('#branch-json')).not.toContainText('Planning only');
  await page.locator('#cancel-branch').click();
  await panel.getByRole('button', {name:'Remove assessment'}).click();
  await expect(panel).toContainText('0/2 graded');
  await page.locator('#demo').click();
  await start(page);
  await expect(panel).toContainText('0/3 graded');
  await expect(panel).not.toContainText('Planning only');
  expect(sent).toEqual([]);
});

test('a paired candidate with the same span ID in another trace can regress', async ({explorer:page}) => {
  const a = JSON.parse(demoTrace).resourceSpans[0].scopeSpans[0].spans.at(-1);
  const b = structuredClone(a);
  b.traceId = 'f'.repeat(32);
  for (const attr of b.attributes.filter(a => a.key.endsWith('.messages'))) {
    const messages = JSON.parse(attr.value.stringValue);
    messages[0].parts[0].content = attr.key.includes('input') ? 'Summarize again' : 'No discrepancy';
    attr.value.stringValue = JSON.stringify(messages);
  }
  await upload(page, [a,b]);
  const panel = await start(page);
  await grade(panel);
  await panel.locator('.refs button').last().click();
  await expect(page.locator('#trace')).toHaveValue(b.traceId);
  await panel.getByLabel('Reuse criterion').selectOption({index:1});
  await expect(panel.getByLabel('Prompt version')).toHaveValue('B');
  await save(panel);
  await expect(panel.getByRole('status')).toContainText('Contradicted');
  await expect(panel).toContainText('discount · Regression');
  await expect(panel).toContainText('2/2 graded · 1/2 passed (50.0%)');
  await panel.getByRole('combobox', {name:'Judge', exact:true}).selectOption('human');
  await expect(panel.getByLabel('Human judgment')).toHaveValue('insufficient');
  await panel.getByLabel('Human judgment').selectOption('supported');
  await panel.getByRole('textbox', {name:'Criterion', exact:true}).fill('Updated wording');
  await expect(panel.getByLabel('Human judgment')).toHaveValue('insufficient');
  await save(panel);
  await expect(panel).toContainText('Human judgments · 0/1 graded');
  await expect(panel).toContainText('Different criteria or judges');
});

test('an answer without a complete prompt stays ungraded and reimport clears the notebook', async ({explorer:page}) => {
  const span = JSON.parse(demoTrace).resourceSpans[0].scopeSpans[0].spans.at(-1);
  span.attributes = span.attributes.filter(a => a.key !== 'gen_ai.input.messages');
  await upload(page, [span]);
  const panel = await start(page);
  await grade(panel);
  await expect(panel.getByRole('status')).toContainText('Insufficient evidence');
  await expect(panel).toContainText('Message delivery is unverified');
  await expect(panel).toContainText('0/1 graded');
  await upload(page, [span], false);
  await expect(notebook(page)).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText('review-v1');
  await upload(page, [span]);
  await start(page);
  await expect(panel.getByLabel('Task ID')).toHaveValue('');
});

test('human assessments stay local and render user labels as text on narrow screens', async ({explorer:page}) => {
  await page.setViewportSize({width:390,height:844});
  await page.locator('#spans button').last().click();
  const panel = await start(page);
  await panel.getByRole('combobox', {name:'Judge', exact:true}).selectOption('human');
  await panel.getByLabel('Task ID').fill('private-task-' + 'a'.repeat(65));
  await panel.getByLabel('Rubric version').fill('private-version');
  await panel.getByRole('textbox', {name:'Criterion', exact:true}).fill('<em>private-criterion</em>');
  await panel.getByLabel('Human judgment').selectOption('supported');
  await save(panel);
  await expect(panel.getByRole('status')).toContainText('Supported · Human review');
  await expect(panel).toContainText('<em>private-criterion</em>');
  await expect(panel.locator('em')).toHaveCount(0);
  await panel.locator('.refs button').first().click();
  await panel.getByLabel('Reuse criterion').selectOption({index:1});
  await expect(panel.getByLabel('Human judgment')).toHaveValue('insufficient');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(await page.evaluate(() => JSON.stringify([localStorage,sessionStorage]))).not.toContain('private-');
  await page.reload();
  await start(page);
  await expect(panel).not.toContainText('private-criterion');
});
