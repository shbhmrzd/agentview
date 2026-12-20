import test from 'node:test';
import assert from 'node:assert/strict';
import {timelineFrame} from '../../internal/dashboard/web/timeline-frame.mjs';

const ref = (lane,index) => ({lane,index});
const steps = [ref(0,0),ref(1,0),ref(0,1),ref(1,1),ref(0,2)].map(p => ({...p,links:[]}));
steps[0].links = [{...ref(1,0),requires:ref(0,1)}];
steps[3].links = [ref(0,2)];
steps[4].links = [ref(1,1)];

test('timeline reveal withholds future links and separate supporting receipts', () => {
  const open = n => timelineFrame(steps,n);
  assert.deepEqual(open(1).lengths,[1]);
  assert.deepEqual(open(2).links(steps[0]),[]);
  assert.deepEqual(open(3).links(steps[0]),steps[0].links);
  assert.deepEqual(open(4).links(steps[3]),[]);
  assert.deepEqual(open(4).links(steps[4]),[]);
  assert.deepEqual(open(5).links(steps[3]),[ref(0,2)]);
  assert.deepEqual(open(5).lengths,[3,2]);
  assert.deepEqual(open(1).links(steps[0]),[]);
});

test('timeline reveal rejects positions outside the frozen read', () => {
  for (const n of [null,0,-1,1.5,6,NaN]) assert.throws(() => timelineFrame(steps,n));
});
