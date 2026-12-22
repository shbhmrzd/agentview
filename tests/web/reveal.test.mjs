import test from 'node:test';
import assert from 'node:assert/strict';
import {revealTarget} from '../../internal/dashboard/web/reveal.mjs';

const row = {id:'1'.repeat(32),reveal_ref:'2'.repeat(32),status:'watching',agent:'codex',session_id:'synthetic',path:'private'};
const target = patch => revealTarget({include_content:false, sessions:[{...row,...patch}]},row.id);

test('reveal only forwards the selected identity and a current observer reference',()=>{
  for (const agent of ['codex','claude','rovo'])
    assert.deepEqual(target({agent}),{agent,id:row.id,ref:row.reveal_ref,session_id:'synthetic'});
  for (const patch of [{status:'degraded'},{status:'indexing'},{agent:'copilot'},{reveal_ref:undefined},
                       {reveal_ref:'short'},{session_id:''},{id:'3'.repeat(32)}])
    assert.equal(target(patch),undefined);
  assert.equal(revealTarget(null,row.id),undefined);
  assert.equal(revealTarget({include_content:true,sessions:[row]},row.id),undefined);
});
