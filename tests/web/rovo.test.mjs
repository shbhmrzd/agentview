import test from 'node:test';
import assert from 'node:assert/strict';
import {sessionActivity,visibleSessions,providerName,providerIcon,titleSourceLabel} from '../../internal/dashboard/web/helpers.mjs';
import {groupConversations,visibleConversations} from '../../internal/dashboard/web/conversations.mjs';

test('Rovo replacements are saved snapshot changes, never newly executed activity',()=>{
 const now=Date.now(),s={id:'rovo',agent:'rovo',status:'watching',capture_mode:'snapshot_observation',session_id:'one',context:{},last_activity:new Date(now).toISOString()};
 assert.equal(sessionActivity(s,true,now).kind,'quiet');
 const changed={...s,snapshot_updated_at:new Date(now-1000).toISOString()};
 assert.equal(sessionActivity(changed,true,now).kind,'snapshot');
 assert.match(sessionActivity(changed,true,now).detail,/does not prove new execution/);
 assert.equal(sessionActivity({...changed,status:'degraded'},true,now).kind,'unavailable');
 assert.deepEqual(visibleSessions([s,changed],'rovo','','updates',now),[changed]);
 const grouped=groupConversations([changed]);assert.equal(visibleConversations(grouped.conversations,'rovo','','updates',now).length,1);
 assert.equal(providerName('rovo'),'Rovo');assert.equal(providerIcon('rovo'),'R');
 assert.match(titleSourceLabel('metadata'),/separately observed/);assert.match(titleSourceLabel('window_request'),/earlier requests may be omitted/);
});
