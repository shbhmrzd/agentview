import test from 'node:test';
import assert from 'node:assert/strict';
import {timelineFrame} from '../../internal/dashboard/web/timeline-frame.mjs';
import {timelineDetails} from '../../internal/dashboard/web/timeline-details.mjs';

const request = id => ({id,call_id:'test',kind:'tool.requested'});
const result = id => ({id:id+'-result',call_id:'test',kind:'tool.result',correlation_status:'paired',request:request(id)});
const lane = (id,...events) => ({history:{session:{id},events}});
const step = (lane,index,links=[]) => ({lane,index,links});

test('the same call ID in multiple lanes keeps distinct results and late links', () => {
  const lanes = [lane('p',request('a'),result('a'),{kind:'message.assistant',preceding_calls:['test']}),
    lane('c',request('b'),result('b'))];
  const steps = [step(0,0),step(1,0),step(1,1),step(0,1),step(0,2)];
  const inspect = (n,i) => timelineDetails(timelineFrame(steps,n),lanes,steps[i]);
  assert.deepEqual(inspect(3,0).links,[]);
  assert.deepEqual(inspect(3,1).links,[{label:'Result',lane:1,index:1}]);
  assert.equal(inspect(3,3),undefined);
  assert.deepEqual(inspect(4,3).links,[{label:'Request',lane:0,index:0}]);
  assert.deepEqual(inspect(5,3).links.at(-1),{label:'Following reply',lane:0,index:2});
  assert.deepEqual(inspect(2,1).links,[]);
});

test('a second result withdraws a provisional pair in this source only', () => {
  const lanes = [lane('p',request('a'),result('a'),result('b'))];
  const steps = [step(0,0),step(0,1),step(0,2)];
  const view = n => timelineDetails(timelineFrame(steps,n),lanes,steps[0]);
  assert.equal(view(2).links.length,1);
  assert.equal(view(3).links.length,0);
  assert.match(view(3).note,/Reused/);
});

test('a verified Codex return can lead to the next parent action but never across a new turn', () => {
  const lanes = [lane('p',{kind:'agent.message',turn_id:'one'},request('a')),lane('c',{kind:'message.assistant'})];
  const steps = [step(1,0),step(0,0,[{label:'Child answer',lane:1,index:0}]),step(0,1)];
  const read = n => timelineDetails(timelineFrame(steps,n),lanes,steps[1]);
  assert.equal(read(2).links.length,1);
  assert.deepEqual(read(3).links.at(-1),{label:'Next in source',lane:0,index:1});
  assert.match(read(3).note,/cannot establish/);
  lanes[0].history.events[1].turn_id = 'two';
  assert.equal(read(3).links.length,1);
  lanes[0].history.events[1] = {kind:'message.user'};
  assert.equal(read(3).links.length,1);
});
