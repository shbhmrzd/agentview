import test from 'node:test';
import assert from 'node:assert/strict';
import {resumeCommand} from '../../internal/dashboard/web/conversations.mjs';

const id = '0191880a-1234-7567-8abc-123456789abc';
const main = {agent:'codex',session_id:id,id:'source',generation:3,status:'watching',capture_mode:'file_observation',
  title:'not a command',directory:'/demo/project with spaces',context:{git_branch:'topic'}};

test('resume commands use a fixed provider invocation and literal full UUID only', () => {
  const claude = {...main,agent:'claude',id:'claude'};
  const snapshot = {sessions:[main,claude,{...claude,id:'worker',context:{agent_id:'worker'}}]};
  assert.equal(resumeCommand(main,snapshot), `codex resume ${id}`);
  assert.equal(resumeCommand(claude,snapshot), `claude --resume ${id}`);
  for (const session_id of ['',null,{},[id],id.slice(0,8),id+'\n','--last','topic',id+';echo other']) {
    const source = {...main,session_id};
    assert.equal(resumeCommand(source,{sessions:[source]}),'');
  }
});

test('do not offer commands for workers, duplicate or stale main sources or other providers', () => {
  for (const patch of [{agent:'rovo'},{agent:'copilot'},{capture_mode:'snapshot_observation'},{status:'indexing'},
    {status:'unavailable'},{parent_evidence:'Claude transcript directory layout'},
    ...[{parent_thread_id:id},{agent_id:'helper'},{subagent_kind:'guardian'},{agent_path:'/root/worker'},{history_start_ordinal:0}]
      .map(context => ({context}))]) {
    const source = {...main,...patch};
    assert.equal(resumeCommand(source,{sessions:[source]}),'');
  }
  for (const snapshot of [null,{sessions:[]},{sessions:[{...main,generation:4}]},
    {sessions:[main],desktop_indexing:{codex:true}},
    {sessions:[main,{...main,id:'copy',session_id:id.toUpperCase()}]}]) {
    assert.equal(resumeCommand(main,snapshot),'');
  }
});
