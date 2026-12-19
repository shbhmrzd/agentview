import {test, expect} from './trace-server.mjs';
import {demoTrace} from '../../internal/dashboard/web/trace-demo.mjs';

const panel = page => page.locator('#details .assessments');

async function openPair(page, sameTrace = false) {
  const spans = JSON.parse(demoTrace).resourceSpans[0].scopeSpans[0].spans;
  const b = structuredClone(spans.at(-1));
  b.traceId = sameTrace ? b.traceId : 'b'.repeat(32);
  b.spanId = '0000000000000011';
  delete b.parentSpanId;
  b.endTimeUnixNano = String(BigInt(b.startTimeUnixNano) + 20000000n);
  const answer = b.attributes.find(a => a.key === 'gen_ai.output.messages').value;
  const messages = JSON.parse(answer.stringValue);
  messages[0].parts[0].content = 'The test passed.';
  answer.stringValue = JSON.stringify(messages);
  b.attributes.push({key:'gen_ai.usage.cache_read.input_tokens',value:{intValue:'17'}});
  spans.push(b);
  const payload = JSON.stringify({resourceSpans:[{scopeSpans:[{spans}]}]});
  await page.locator('#with-content').check();
  await page.locator('#trace-file').setInputFiles({name:'pair.json',mimeType:'application/json',buffer:Buffer.from(payload)});
  await expect(page.locator('#mode')).toContainText('Content enabled');
  await page.locator('#spans button').filter({hasText:'Answer the developer'}).first().click();
  const book = panel(page);
  await book.locator('summary').click();
  await book.getByLabel('Task ID').fill('diagnosis');
  await book.getByLabel('Rubric version').fill('v1');
  await book.getByRole('textbox',{name:'Criterion',exact:true}).fill('Reports the expected discount');
  await book.getByRole('combobox',{name:'Judge',exact:true}).selectOption('contains');
  await book.getByLabel('Expected answer').fill('expects 20%');
  const save = book.getByRole('button',{name:'Save assessment'});
  await save.click();
  await book.locator('.refs button').last().click();
  await book.getByLabel('Reuse criterion').selectOption({index:1});
  await save.click();
  await book.getByText('Compare trace efficiency',{exact:true}).click();
  return book.locator('.efficiency');
}

test('elapsed and usage remain beside the actual verdict, with links back to source records', async ({explorer:page}) => {
  await page.setViewportSize({width:390,height:844});
  const view = await openPair(page);
  await expect(view).toContainText('1/1 tasks');
  await expect(view).toContainText('A 1/1 · B 0/1');
  const table = view.getByRole('table');
  await expect(table).toContainText('diagnosis · Rubric v1');
  await expect(table).toContainText('4800 ms');
  await expect(table).toContainText('20 ms');
  await expect(table).toContainText('Cache read 17 · 1/1');
  await expect(table).toContainText('Possible retries');
  await expect(table.getByRole('button',{name:'Contradicted'})).toBeVisible();
  await view.getByText(/A · Source spans/).click();
  await expect(view.locator('button').filter({hasText:'Possible retry'})).toHaveCount(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await view.locator('button').filter({hasText:'Possible retry'}).click();
  await expect(page.locator('#details h3')).toHaveText('Retry with correct path');
  await panel(page).getByText('Compare trace efficiency',{exact:true}).click();
  await panel(page).locator('.efficiency').getByRole('button',{name:'Contradicted'}).click();
  await expect(page.locator('#trace')).toHaveValue('b'.repeat(32));
  await expect(page.locator('#details')).toContainText('The test passed.');
});

test('same-trace assignments still compare answers but cannot claim the workflow effort twice', async ({explorer:page}) => {
  const view = await openPair(page, true);
  await expect(panel(page)).toContainText('diagnosis · Regression');
  await expect(view).toContainText('0/1 tasks');
  await expect(view.getByRole('table')).toHaveCount(0);
  await view.getByText(/Tasks outside comparison/).click();
  await expect(view).toContainText('two distinct traces');
});
