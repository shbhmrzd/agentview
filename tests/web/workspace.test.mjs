import test from 'node:test';
import assert from 'node:assert/strict';
import {parseTabs} from '../../internal/dashboard/web/workspace.mjs';

test('restore only bounded opaque references, no arbitrary fields or repeated IDs', () => {
  const key = 'a'.repeat(32);
  const tab = {key,mode:'live',path:'secret'};
  assert.deepEqual(parseTabs({tabs:[null,{},tab,tab,{key:'secret',mode:'history'}],active:key,token:'secret'}),
    {tabs:[{key,mode:'live'}],active:key});
  assert.deepEqual(parseTabs({tabs:[{key,mode:'invalid'}],active:key}),{tabs:[],active:''});
  assert.equal(parseTabs({tabs:Array.from({length:10},(_,i)=>({key:String(i).repeat(32),mode:'history'}))}).tabs.length,9);
});
