import {test,expect} from '@playwright/test';
import {spawn} from 'node:child_process';
import {mkdtemp,writeFile,rename,mkdir,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
let root,path,server,url;
const history=(count=245)=>JSON.stringify({id:'rovo-demo',workspace_path:'/demo/rovo-project',fork_data:{parent_id:'unrelated'},is_subagent:true,message_history:[
 ...Array.from({length:count},(_,i)=>({kind:'response',parts:[{part_kind:'thinking',content:'NEVER_DISPLAY_PRIVATE'},{part_kind:'text',content:`Rovo history ${i}`}]})),
 ...(count ? [{kind:'response',parts:[{part_kind:'tool-call',tool_name:'bash',tool_call_id:'demo-call',args:{command:'DEMO_INPUT'}}]},{kind:'request',parts:[{part_kind:'tool-return',tool_name:'bash',tool_call_id:'demo-call',content:'DEMO_RESULT',outcome:'denied'}]}] : [])
]});
async function replace(data){await writeFile(path+'.tmp',data);await rename(path+'.tmp',path);}
test.beforeEach(async({page})=>{
 root=await mkdtemp(join(tmpdir(),'agentview-rovo-ui-'));path=join(root,'session_context.json');
 await writeFile(path,history());await writeFile(join(root,'metadata.json'),JSON.stringify({title:'Rovo investigation',workspace_path:'/demo/sidecar'}));
 server=spawn(resolve('bin/agentview'),['serve','--agent','rovo','--dir',root,'--include-content','--poll','100ms','--listen','127.0.0.1:0'],{stdio:['ignore','pipe','pipe']});
 url=await new Promise((resolve,reject)=>{let output='';const timer=setTimeout(()=>reject(new Error('startup timeout')),10000);server.once('error',reject);server.stdout.on('data',data=>{output+=data;const match=output.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[A-Za-z0-9]+/);if(match){clearTimeout(timer);resolve(match[0]);}});});
 await page.goto(url);await page.locator('#tour-skip').click();await page.locator('#window').selectOption('all');await expect(page.locator('#session-list')).toContainText('Rovo investigation');await page.locator('#session-list button').first().click();
});
test.afterEach(async()=>{if(server&&server.exitCode===null)await new Promise(resolve=>{server.once('exit',resolve);server.kill('SIGTERM');});if(root)await rm(root,{recursive:true,force:true});});

test('Rovo snapshot navigation exposes paired payloads, outcomes, and evidence limits',async({page})=>{
 await expect(page.locator('#detail-provider')).toHaveText('ROVO');await expect(page.locator('#live-tab')).toContainText('Latest snapshot');
 await expect(page.locator('#detail-status')).toHaveText('Saved snapshot');await expect(page.locator('#activity-hint')).toContainText('read separately');
 await expect(page.locator('#window option[value="updates"]')).toHaveText('Recent changes (2 min)');
 await page.locator('#take-tour').click();for(let i=0;i<3;i++)await page.locator('#tour-next').click();await expect(page.locator('#tour-description')).toContainText('Agent tree is unavailable');await page.locator('#tour-skip').click();
 await expect(page.locator('#agents-tab')).toBeHidden();await expect(page.locator('#search-session')).toBeHidden();
 await expect(page.locator('#timeline')).toContainText('Rovo history 244');await expect(page.locator('#view-note')).toContainText('127 earlier');
 const result=page.locator('details.tool[data-kind="tool.result"]');await result.locator(':scope > summary').click();await expect(result).toContainText('native denied');await expect(result).toContainText('DEMO_RESULT');
 await result.locator('.paired-request > summary').click();await expect(result.locator('.paired-request')).toContainText('DEMO_INPUT');
 await result.locator(':scope > .provenance > summary').click();await expect(result.locator(':scope > .provenance')).toContainText('snapshot revision');await expect(result.locator(':scope > .provenance')).toContainText('part 491');
 await expect(page.locator('body')).not.toContainText('NEVER_DISPLAY_PRIVATE');
 await page.locator('#previous-history').click();await expect(page.locator('#view-note')).toContainText('7 earlier');await page.locator('#next-history').click();await expect(page.locator('#timeline')).toContainText('Rovo history 244');
 // A new revision must invalidate old page cursors, while retaining the old display.
 await replace(history(2));await expect(page.locator('#detail-status')).toHaveText('Snapshot changed');await expect(page.locator('#view-note')).toContainText('newer snapshot');
 await page.locator('#previous-history').click();await expect(page.getByRole('alert')).toContainText('Refresh');await expect(page.locator('#timeline')).toContainText('Rovo history 244');
 await page.locator('#refresh-history').click();await expect(page.getByRole('alert')).toHaveCount(0);await expect(page.locator('#timeline')).not.toContainText('Rovo history 244');
 await page.locator('#live-tab').click();await expect(page.locator('#timeline')).toContainText('Rovo history 1');await expect(page.locator('#view-note')).toContainText('not newly executed actions');
 await replace(history(0));await expect(page.locator('#timeline')).toContainText('no displayable records');await expect(page.locator('#live-count')).toHaveText('0');
});

test('Rovo partial saves retain accepted contents, recover, and discover new sessions',async({page})=>{
 await page.locator('#live-tab').click();await expect(page.locator('#timeline')).toContainText('Rovo history 244');
 await replace('{"id":');await expect(page.locator('#detail-status')).toHaveText('Snapshot unreadable');await expect(page.locator('#timeline')).toContainText('Rovo history 244');
 await rename(path,path+'.away');await expect(page.locator('#detail-status')).toHaveText('Source unavailable');await expect(page.locator('#timeline')).toContainText('Rovo history 244');
 await replace(history(2));await expect(page.locator('#detail-status')).toHaveText('Snapshot changed');await expect(page.locator('#timeline')).toContainText('Rovo history 1');await expect(page.locator('#timeline')).not.toContainText('Rovo history 244');
 await writeFile(join(root,'metadata.json'),JSON.stringify({title:'Renamed independently'}));await expect(page.locator('#session-list')).toContainText('Renamed independently');
 await mkdir(join(root,'new'));await writeFile(join(root,'new','session_context.json'),JSON.stringify({id:'new-rovo-session',message_history:[]}));await expect(page.locator('#session-list button')).toHaveCount(2);
 await expect(page.locator('#detail-status')).not.toHaveText('New activity');
});

test('repeated Rovo bash commands link the saved failure and possible retry',async({page})=>{
 const run=(id,outcome)=>[
  {kind:'response',parts:[{part_kind:'tool-call',tool_name:'bash',tool_call_id:id,args:{command:'go test ./...'}}]},
  {kind:'request',parts:[{part_kind:'tool-return',tool_name:'bash',tool_call_id:id,content:'result '+id,outcome}]},
  {kind:'response',parts:[{part_kind:'text',content:'reply '+id}]},
 ];
 await replace(JSON.stringify({id:'rovo-demo',message_history:[...run('first','failed'),...run('second','success')]}));
 await expect(page.locator('#detail-status')).toHaveText('Snapshot changed');
 await page.getByRole('button',{name:'Repeated work',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Repeated work'});
 await expect(dialog).toContainText('Saved snapshot only');
 await expect(dialog).toContainText('bash × 2');
 await expect(dialog.getByRole('heading',{name:'bash · command'})).toBeVisible();
 await dialog.getByRole('button',{name:/^Result ·/}).click();
 await expect(dialog.locator('article')).toContainText('result first');
 await dialog.getByLabel('Occurrence').selectOption('1');
 await expect(dialog).toContainText('Possible retry ·');
 await dialog.getByRole('button',{name:/^Following reply/}).click();
 await expect(dialog.locator('article')).toContainText('reply second');
});
