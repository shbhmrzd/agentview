import {test} from 'node:test';
import assert from 'node:assert/strict';
import {inspectTools} from '../../internal/dashboard/web/inspector.mjs';

const a = {id:'a',kind:'tool.requested',call_id:'x'};
const b = {id:'b',kind:'tool.result',call_id:'x',request:a,correlation_status:'paired'};

test('inspector matches a linked request even outside the visible page',()=>{
  assert.deepEqual(inspectTools([a,b]).calls,[{request:a,result:b}]);
  assert.deepEqual(inspectTools([b]).calls,[{request:a,result:b}]);
  const other={...a,id:'other'};
  assert.deepEqual(inspectTools([other,b]).calls,[{request:other},{request:a,result:b}]);
});
test('never infer links from adjacency, replays, ambiguous IDs or other participant lanes',()=>{
  for(const patch of [{participant:'other'},{call_id:'z'},{checkpoint_replay:true},{partial_record:true},
    {correlation_status:'unknown'},{request:null},{request:{...a,partial_record:true}}]) {
    assert.equal(inspectTools([a,{...b,...patch}]).calls.length,2);
  }
  assert.equal(inspectTools([a,b,b]).calls.length,3);
  assert.equal(inspectTools([a,a,b]).calls.length,3);
});
