import {visibleSessions, prettyContent, age, relatedSessions, resolveTarget, filterEvents, sessionActivity, agentForest, linkedChildren, spawnInstruction, toolEvidence, parentFollowupTarget, titleSourceLabel, splitDiagnostics, providerName, providerIcon} from './helpers.mjs';
import {createTour} from './tour.mjs';
import {groupConversations, visibleConversations, conversationActivity, shortID} from './conversations.mjs';
import {createVerification, supportsVerification} from './verification-panel.mjs';
import {createAttention, failureLabel, failureTime} from './attention.mjs';
import {createFailureTrail} from './failure-trail.mjs';
import {createFailureTree} from './failure-tree-panel.mjs';
import {createReveal} from './reveal.mjs';
import {createInspector} from './inspector.mjs';
import {createActiveWork} from './active-work.mjs';
import {createWorkspace} from './workspace.mjs';
import {createOutline} from './outline.mjs';
import {extractEditedFiles, formatToolRequest, formatToolResult, renderDiffBlock, renderFilesView, renderOutputBlock, resumeCommand} from './files.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';

const $ = id => document.getElementById(id);
const fragment = new URLSearchParams(location.hash.slice(1));
let token = fragment.get('token') || '';
try { token ||= sessionStorage.getItem('agentview-token') || ''; if (fragment.has('token')) sessionStorage.setItem('agentview-token', token); } catch { /* The current URL token still works when storage is disabled. */ }
const menuLink = fragment.has('failure');
// Never substitute the most recent conversation for a missing menu target.
let sessionLink = menuLink ? null : window.agentViewSession;
delete window.agentViewSession;
const explicitTarget = menuLink || !!sessionLink;
let allowDefaultSelection = !explicitTarget;
let overview = false;
if (fragment.has('token') || menuLink) history.replaceState(null, '', location.pathname);
let snapshot = {sessions: [], roots: [], diagnostics: {}}, provider = 'all', selected = '', mode = 'history';
let historyController, historyVersion = 0, currentHistory = null, currentLive = [], lastTimeline = '', lastRows = '', connected = false;
let previousPages = [], forwardPages = [], historyLoading = false, historyError = '', historyRecovery = '', historyQuery = {}, searchProgress = '';
let locatingOutlineEntry = false;
let participant = '';
let detailedSession = null, currentTree = null;
let filesController, filesVersion = 0, filesState = {loading: false, error: '', progress: '', noContent: false, result: null, limited: false, sourceID: ''};
let inventory = groupConversations([]), listMode = 'conversations';
let tourStorage, everConnected = false;
try { tourStorage = localStorage; } catch { /* Private browser settings may disable storage. */ }
const tour = createTour({document, storage: tourStorage, getContext: () => ({sessions: snapshot.sessions.length, includeContent: snapshot.include_content, agent: session()?.agent, hasRovo: snapshot.roots.some(root => root.agent === 'rovo')})});
const outline = createOutline({document, api, onJump: anchor => loadHistory('', anchor)});

const verification = createVerification({api, inventory: () => connected ? snapshot : null,
  selected: () => selected, provenance});
const failureView = {api, inventory: () => connected ? snapshot : null,
  selected: () => selected, provenance, navigate: id => { mode = 'history'; navigateAgent(id); }};
const failureTree = createFailureTree(failureView);
$('failure-tree-open').onclick = () => failureTree.open();
const trail = createFailureTrail({...failureView, openTree:failureTree.open});
const attention = createAttention({
  element, agentName, supportsVerification, onVerify: verification.open, saveReview,
  onView(source, {global} = {}) {
    if (global) clearListFilters();
    selectSession(source.id, 'history', true);
    $('event-type').focus();
  }
});

const reveal = createReveal({element, notice, read: () => ({inventory:connected ? snapshot : null, selected}), focusedCall: () => inspector.callID()});
const inspector = createInspector({element,provenance,canReveal:() => !$('reveal-open').hidden});
const workspace = createWorkspace({
  element, notice,
  read: () => ({sessions:snapshot.sessions, selected, mode, connected}),
  open(id, view) {
    provider = 'all'; $('window').value = 'all'; $('search').value = '';
    selectSession(id, view);
  }
});

const work = createActiveWork({
  root: $('active-work'),
  onOpen(source) {
    clearListFilters();
    selectSession(source.id, 'history');
    $('history-tab').focus();
  },
  onBrowse() {
    clearListFilters();
    browseSessions();
    $('search').focus();
  },
  onAttention: attention.openAll,
  onFailures(source) {
    clearListFilters();
    selectSession(source.id, 'history', true);
    $('event-type').focus();
  },
});

function clearListFilters() {
  provider = 'all';
  $('window').value = 'all';
  $('search').value = '';
}

function setOverview(show) {
  if (overview === show) return;
  overview = show;
  $('active-work').hidden = !show;
  $('keep').hidden = show;
  $('active-nav').classList.toggle('selected', show);
  $('active-nav').setAttribute('aria-pressed', String(show));
  document.querySelector('.workspace-heading').hidden = show;
  document.querySelector('.workspace').hidden = show;
  document.title = show ? 'AgentView · Active work' : 'AgentView · Conversations';
  lastRows = '';
  notice('');
  if (show) {
    // Stop detail reads and revoke private content on return to the overview.
    sessionLink = null;
    reveal.hide();
    inspector.close();
    historyController?.abort();
    historyVersion++;
    filesController?.abort();
    filesVersion++;
    filesState = {loading: false, error: '', progress: '', noContent: false, result: null, limited: false, sourceID: ''};
    selected = '';
    mode = 'history';
    currentHistory = detailedSession = currentTree = null;
    currentLive = [];
    notice('', 'live');
  }
}

function browseSessions() {
  setOverview(false);
  allowDefaultSelection = true;
  renderList();
  renderHeading();
}

$('active-nav').onclick = () => {
  setOverview(true);
  renderList();
  workspace.refresh();
  $('active-work').focus();
};
// The walkthrough highlights controls in the conversation browser.
for (const id of ['tour-next', 'tour-payload-shortcut']) {
  $(id).addEventListener('click', () => { if (overview) browseSessions(); }, true);
}
$('attention-open').addEventListener('click', event => {
  if (overview) {
    event.stopImmediatePropagation();
    attention.openAll();
  }
}, true);

function element(tag, className, text) { const el = document.createElement(tag); if (className) el.className = className; if (text != null) el.textContent = text; return el; }
async function api(path, signal) {
  const response = await fetch(path, {headers: {Authorization: `Bearer ${token}`}, cache: 'no-store', signal});
  if (!response.ok) {
    const body = await response.text();
    let detail; try { detail = JSON.parse(body).error; } catch { /* Plain HTTP errors remain readable. */ }
    const error = new Error(detail?.message || body || `HTTP ${response.status}`);
    error.status = response.status; error.code = detail?.code;
    error.recovery = detail?.recovery || (response.status === 409 ? 'refresh' : 'retry');
    throw error;
  }
  return response.json();
}
const notices = {action: '', connection: '', live: '', metadata: ''};
function notice(text, channel = 'action') {
  notices[channel] = text;
  $('notice').textContent = Object.entries(notices).filter(([key,value]) => value && (!overview || key !== 'metadata')).map(([,value]) => value).join(' ');
  $('notice').hidden = !$('notice').textContent;
}
function session() { return detailedSession?.id === selected ? detailedSession : snapshot.sessions.find(s => s.id === selected); }
function number(n) { return n == null ? 'Unavailable' : new Intl.NumberFormat().format(n); }
function folderName(root) {
  const parts = root.path.split(/[\\/]/);
  return (parts.at(-1) === 'sessions' ? parts.at(-2) : parts.at(-1)) || root.path;
}

function rovoFolder(source) {
  const root = snapshot.roots.find(r => r.agent === 'rovo' &&
    (source.path.startsWith(r.path + '/') || source.path.startsWith(r.path + '\\')));
  return root ? folderName(root) : '';
}

function agentName(s) { return s.agent === 'rovo' ? rovoFolder(s) || 'Rovo session' : s.context?.agent_path?.split('/').filter(Boolean).pop() || s.context?.name || s.context?.agent_id || (s.context?.parent_thread_id ? `${s.context?.subagent_kind ? `${s.context.subagent_kind} · ` : ''}${s.session_id ? `${s.session_id.slice(0, 8)}…${s.session_id.slice(-4)}` : 'Child agent'}` : 'Main agent'); }
function navigateAgent(id) { provider = 'all'; $('window').value = 'all'; $('search').value = ''; selectSession(id); }

function participantLabel(key, name) {
  if (key === 'root') return 'Main / session';
  if (key === 'unknown') return 'Unattributed';
  return 'Agent · ' + name;
}

function selectParticipant(key) {
  if (key === participant && !historyQuery.call && !historyQuery.after_call) return;
  participant = key;
  historyController?.abort();
  historyVersion++;
  currentHistory = null;
  previousPages = [];
  forwardPages = [];
  historyError = historyRecovery = searchProgress = '';
  historyLoading = false;
  historyQuery = key ? {participant:key} : {};
  if (mode === 'live') renderTimeline(true);
  else searchSession({...historyQuery, query:$('trace-search').value, kind:$('event-type').value});
}

function renderParticipants(pane, s) {
  const lanes = s.participants || [];
  const signature = JSON.stringify(['copilot', s.id, lanes, participant, s.participants_limited]);
  if (pane.dataset.version === signature) return;
  pane.dataset.version = signature;
  pane.replaceChildren(element('span','family-label','PARTICIPANTS'));
  const choice = (key, label) => {
    const button = element('button', 'agent-node' + (key === participant ? ' active' : ''), label);
    button.setAttribute('aria-pressed', String(key === participant));
    button.title = label;
    button.onclick = () => selectParticipant(key);
    pane.append(button);
  };
  choice('', 'All participants');
  for (const lane of lanes) choice(lane.key, participantLabel(lane.key, lane.label));
  if (participant && !lanes.some(lane => lane.key === participant)) choice(participant, 'Selected participant');
  if (s.participants_limited) pane.append(element('span','muted','First 32 participants listed. All participants retains other events.'));
  pane.append(element('span','muted','Recorded IDs only. Metrics cover the whole session.'));
}

function renderRovoCopies(pane, signature, family, s) {
  pane.dataset.version = signature;
  pane.replaceChildren();
  // A migrated session can have two distinct saved windows under the same native ID.
  const copies = family.filter(item => item.session_id === s.session_id);
  if (copies.length > 1 && copies.length <= 100 && listMode === 'conversations') {
    pane.append(element('span', 'family-label', 'SAVED COPIES'));
    const folders = copies.map(rovoFolder);
    const unique = new Set(folders).size === copies.length;
    for (const [index, copy] of copies.entries()) {
      const name = folders[index];
      const label = name && unique ? name : 'Copy ' + (index + 1);
      const button = element('button', 'agent-node' + (copy.id === selected ? ' active' : ''), label);
      button.title = copy.path;
      button.setAttribute('aria-pressed', String(copy.id === selected));
      button.onclick = () => selectSession(copy.id, 'history');
      pane.append(button);
    }
  }
  if (copies.length > 100 && listMode === 'conversations') pane.append(element('span', 'muted', 'Choose All sources to inspect each copy.'));
  pane.append(element('span', 'muted', 'Rovo session · fork and subagent relationships are not reconstructed from these snapshots.'));
}

function renderFamily() {
  const s = session(); if (!s) return;
  const family = relatedSessions(snapshot.sessions, selected);
  const pane = $('agent-family'), signature = JSON.stringify([listMode, family.map(a => [a.id, a.context, a.status, sessionActivity(a, connected).kind]), selected]);
  if (s.agent === 'copilot') renderParticipants(pane, s);
  else if (s.agent === 'rovo') {
    if (pane.dataset.version !== signature) renderRovoCopies(pane, signature, family, s);
  } else if (pane.dataset.version !== signature) {
    pane.dataset.version = signature; pane.replaceChildren();
    pane.append(element('span', 'family-label', `AGENTS · ${family.length}`));
    for (const agent of family.slice(0, 100)) {
      const button = element('button', `agent-node ${agent.id === selected ? 'active' : ''}`, `${agent.context?.parent_thread_id ? '↳ ' : ''}${agentName(agent)}`);
      const activity = sessionActivity(agent, connected);
      button.classList.toggle('has-updates', activity.kind === 'new');
      button.title = `${agent.session_id || agent.id} · ${activity.label}${agent.context?.parent_thread_id ? ` · parent ${agent.context.parent_thread_id} (${agent.parent_evidence})` : ''}`;
      button.setAttribute('aria-label', `${button.textContent}${activity.kind === 'new' ? ' · New activity' : ''}`);
      button.addEventListener('click', () => navigateAgent(agent.id)); pane.append(button);
    }
    if (family.length > 100) pane.append(element('span', 'muted', 'Showing first 100 agents; all remain searchable.'));
    if (s.context?.parent_thread_id && !family.some(a => a.session_id === s.context.parent_thread_id)) pane.append(element('span', 'muted', `Parent ${s.context.parent_thread_id.slice(0, 12)} is not in observed sources.`));
  }
  const m = s.metrics, strip = $('metric-strip'); strip.replaceChildren();
  for (const [label, value] of [['Reported tokens', number(m.usage?.total_tokens)], [s.capture_mode === 'snapshot_observation' ? 'Tool calls in window' : 'Tool calls', number(m.tool_calls)], ['Failure evidence', `${number(m.failure_evidence)} · ${number(m.unknown_outcomes || 0)} unknown tool outcomes`], [s.agent === 'copilot' ? 'Root model selection' : 'Model', s.context?.model || 'Not recorded']]) {
    const metric = element('div', 'metric'); metric.append(element('span', '', label), element('strong', '', value)); strip.append(metric);
  }
}

function metricRow(label, value) { const row = element('div', 'metric-row'); row.append(element('span', '', label), element('strong', '', value)); return row; }
function renderMetrics(pane) {
  const s = session(), m = s.metrics, u = m.usage || {};
  $('view-note').textContent = `Metrics from indexed records in source generation ${s.generation} (${s.reader_id || 'reader unspecified'}). ${m.unsupported_records || 0} unsupported records; metrics cover decoded evidence only. ${s.status === 'indexing' ? 'Indexing is still in progress. ' : ''}${m.partial ? 'Some records/correlations were omitted; counts are partial. ' : ''}These are source observations, not billing or correctness scores.`;
  if (s.capture_mode === 'snapshot_observation') $('view-note').textContent = 'Metrics cover the selected saved snapshot window and reset on each accepted revision. They are partial history counts, not newly executed calls, process liveness, billing, or task correctness.';
  if (s.source_metadata) {
    pane.append(element('h3','','Separate metadata observation'));
    for (const [label,value] of [['Metadata status',s.source_metadata.status],['Metadata observed at',s.source_metadata.observed_at],['Metadata modified at',s.source_metadata.modified_at || 'Unknown']]) pane.append(metricRow(label,value));
    pane.append(element('p','muted',s.source_metadata.detail));
  }
  pane.append(element('h3', '', 'Model & token usage'));
  for (const [label, value] of [[s.agent === 'copilot' ? 'Root model selection' : 'Model', s.context?.model || 'Not recorded'], ['Reasoning effort', s.context?.effort || 'Not recorded'], ['Context capacity', number(s.context?.context_window)], ['Input tokens (provider semantics)', number(u.input_tokens)], ['Cache read tokens', number(u.cached_input_tokens)], ['Cache write tokens', number(u.cache_write_input_tokens)], ['Output tokens', number(u.output_tokens)], ['Reasoning output tokens', number(u.reasoning_output_tokens)], ['Total tokens', number(u.total_tokens)], ['Usage source', m.usage_basis || 'Not recorded'], ['Usage recorded at', m.usage_at ? new Date(m.usage_at).toLocaleString() : 'Not recorded']]) pane.append(metricRow(label,value));
  pane.append(element('p', 'muted', 'Codex input includes cached reads. Claude input excludes cache reads and writes. Cumulative counters are replaced, never summed; inherited fork history can be included. No cross-agent billing total is inferred.'));
  pane.append(element('h3', '', 'Tool activity'));
  for (const [name, tool] of Object.entries(m.tools || {}).sort((a,b) => b[1].calls-a[1].calls)) {
    pane.append(metricRow(name, `${tool.calls} calls · ${tool.results} paired results · ${tool.errors} flagged errors${tool.timed ? ` · ${Math.round(tool.total_ms/tool.timed)} ms mean recorded gap (${tool.timed} pairs)` : ''}`));
  }
  if (!Object.keys(m.tools || {}).length) pane.append(element('p', 'muted', 'No tool calls indexed.'));
  pane.append(element('p', 'muted', 'Time is the gap between recorded call and result timestamps, not model latency or pure tool execution time. Failures count supported error flags or recorded process exits. Unknown outcomes remain unknown; a nonzero process exit does not establish overall task failure.'));
  pane.append(element('h3', '', 'Outcome & relationships'));
  pane.append(metricRow('Last recorded turn event', m.last_turn || 'Not recorded'), metricRow('Message blocks', number(m.messages)), metricRow('Turns started', number(m.turns)), metricRow('Accuracy / task success', 'Unavailable — requires evaluation evidence'), metricRow('Estimated cost (provider report)', m.reported_stats?.estimated_cost_usd == null ? 'Not recorded' : `$${m.reported_stats.estimated_cost_usd.toFixed(4)}`), metricRow('Process state', 'Unknown'), metricRow('Parent thread', s.context?.parent_thread_id || 'Not recorded'), metricRow('Relationship evidence', s.parent_evidence || 'Not recorded'));
  for (const [label, value] of [['Unknown tool outcomes', m.unknown_outcomes], ['Compaction boundaries', m.compactions], ['Hook failures', m.hook_errors], ['API errors', m.api_errors], ['Reported API duration (ms)', m.reported_stats?.api_duration_ms], ['Reported API duration excluding retries (ms)', m.reported_stats?.api_without_retries_ms], ['Reported tool duration (ms)', m.reported_stats?.tool_duration_ms]]) pane.append(metricRow(label, number(value)));
  pane.append(element('p', 'muted', 'API durations are provider-reported cumulative totals. Their difference is not evidence of a specific retry cause.'));
  pane.append(metricRow('Inherited context records omitted', number(m.inherited_records)));
  for (const [label, value] of [['Agent path', s.context?.agent_path], ['Agent nickname', s.context?.name], ['Agent role', s.context?.role], ['Subagent type', s.context?.subagent_kind], ['Native agent ID', s.context?.agent_id]]) if (value) pane.append(metricRow(label,value));
  if (s.context?.forked_from_id) {
    const target = resolveTarget(snapshot.sessions, s, s.context.forked_from_id);
    const row = metricRow('Forked from', s.context.forked_from_id);
    if (target) { const button = element('button', 'agent-node', 'Open fork source'); button.onclick = () => navigateAgent(target.id); row.append(button); } pane.append(row);
  }
}

function eventTime(e) { return e.time ? new Date(e.time).toLocaleTimeString() : 'Time unknown'; }
function provenance(e) {
  const details = element('details', 'provenance'); details.dataset.key = `provenance:${e.id || e.sequence}`; details.append(element('summary', '', 'Record provenance'));
  const position = e.source?.kind === 'snapshot' ? `snapshot revision ${e.source.revision} · part ${e.source.item_index ?? '?'}` : `bytes ${e.source?.offset ?? '?'}–${e.source?.end_offset ?? '?'}`;
  details.append(element('pre', '', `${e.native_type || e.kind}\n${e.source?.path || ''}\nReader ${e.source?.reader_id || 'unspecified'} · local generation ${e.source?.generation ?? '?'} · ${position}\n${e.time || 'Source time unknown'} (${e.time_status || 'unknown'})\nObserved/read at: ${e.observed_at || 'unknown'} · ${e.phase || 'phase unavailable'}${e.call_id ? `\nCall ID: ${e.call_id}` : ''}`));
  if (e.participant) details.append(element('pre','', 'Copilot · ' + participantLabel(e.participant,e.native_agent_id) + (e.checkpoint_replay ? ' · Checkpoint replay' : '')));
  return details;
}

function appendEvidence(pane, e, parent = session(), {spawn = false, review = false} = {}) {
  if (e.kind === 'message.assistant' && parent?.context?.parent_thread_id) appendParentFollowup(pane, parent, e);
  const pair = spawn ? element('div', 'spawn-pair') : pane;
  if (e.request) {
    const request = element('details','paired-request');
    request.dataset.key = spawn ? `paired:${pane.dataset.key}` : `paired:${parent?.id}:${e.id || e.sequence}`;
    request.open = spawn;
    request.append(element('summary','',review && !e.request.captured ? 'Matched request metadata' : 'Matched input payload'),element('pre','',e.request.captured ? prettyContent(e.request.content) : 'Content hidden'),provenance(e.request));
    if(e.request.clipped) request.append(element('p','muted',parent?.agent === 'rovo' ? 'Paired request excerpt is bounded. Inspect the tool call in this window, or use the CLI for larger supported payloads.' : 'Request excerpt capped at 1 KiB. See the history page for the full supported payload.'));
    pair.append(request);
  }
  if (spawn) {
    if (!e.request) pair.append(element('p', 'tree-caution', 'No matched input payload in the retained records.'));
    const receipt = element('div', 'spawn-result');
    receipt.append(element('div', 'payload-label', 'Spawn result'), element('pre', 'spawn-receipt', e.captured ? prettyContent(e.content) : 'Content hidden'), provenance(e));
    if (e.clipped) receipt.append(element('p', 'clipped', 'Display limited to 8 KiB.'));
    pair.append(receipt);
    pane.append(pair, element('p', 'spawn-note', 'The spawn result can contain just an agent ID. Check Latest reply for the child’s own words.'));
  }
  const scoped = parent?.agent === 'copilot';
  const lane = scoped ? {participant:e.participant} : {};
  const navigable = !scoped || (e.participant && e.participant !== 'unknown' && !e.checkpoint_replay &&
    (e.correlation_status === 'pending' || e.correlation_status === 'paired'));
  if (navigable && e.call_id && parent && parent.agent !== 'rovo') {
    if (e.kind === 'tool.requested') pane.append(evidenceButton('Find result', parent, {...lane, call:e.call_id, kind:'tool.result'}));
    if (e.kind === 'tool.result') {
      const requestLabel = !e.request ? 'Find requests with this ID' : review && !e.request.captured ? 'Find request record' : 'Open full request';
      pane.append(evidenceButton(requestLabel, parent, {...lane, call:e.call_id, kind:'tool.requested'}));
      pane.append(evidenceButton('Find following reply', parent, {...lane, after_call:e.call_id}));
    }
  }
  if (e.outcome) pane.append(element('p', 'outcome', `Outcome: ${e.outcome.status}${e.outcome.native_status ? ` · native ${e.outcome.native_status}` : ''}${e.outcome.exit_code != null ? ` · exit ${e.outcome.exit_code}` : ''} · ${e.outcome.basis}`));
  if (e.gap) pane.append(element('p','tree-caution',e.gap));
  if (e.preceding_calls?.length) {
    pane.append(element('p','muted',`Next recorded assistant message after results: ${e.preceding_calls.join(', ')}. Chronology does not prove the results were used.`));
    if (parent?.agent !== 'rovo') for (const callID of e.preceding_calls) pane.append(evidenceButton(`Find result ${callID}`, parent, {...lane, call:callID, kind:'tool.result'}));
  }
  if(e.communication) {
    pane.append(element('p','coordination',`${e.communication.author || 'Unknown sender'} → ${e.communication.recipient || 'Unknown recipient'} · ${e.communication.evidence}`));
    for (const [label,id] of [['Open sender',e.communication.author],['Open recipient',e.communication.recipient]]) { const target=resolveTarget(snapshot.sessions,parent,id);if(target){const b=element('button','agent-node',label);b.onclick=()=>navigateAgent(target.id);pane.append(b);} }
  }
  const related = linkedChildren(currentTree && !currentTree.limited ? currentTree.sessions : snapshot.sessions, parent, e);
  for (const child of related) { const b=element('button','agent-node','Open linked child →');b.onclick=()=>navigateAgent(child.id);pane.append(b); }
  if ((e.related_agent_ids?.length || e.related_agent_paths?.length) && !related.length) pane.append(element('p','tree-caution','Spawn returned a child reference, but no unique child source with this parent is available.'));

}

function appendParentFollowup(pane, child, answer) {
  const target = parentFollowupTarget(snapshot.sessions, child, answer);
  if (target.parent) pane.append(evidenceButton('Find parent follow-up', target.parent, target.query));
  else pane.append(element('p', 'tree-caution', target.reason));
}

function renderSources() {
  const units = listMode === 'conversations' ? inventory.conversations : snapshot.sessions;
  const sourceData = JSON.stringify([snapshot.roots, units.map(s => s.agent), provider, listMode, overview]);
  if ($('sources').dataset.version === sourceData) return;
  $('sources').dataset.version = sourceData;
  $('sources').replaceChildren();
  const hasRovo = snapshot.roots.some(root => root.agent === 'rovo');
  document.querySelector('#window option[value="updates"]').textContent = hasRovo ? 'Recent changes (2 min)' : 'New activity (2 min)';
  document.querySelector('.activity-legend').replaceChildren(element('span','activity-dot'), document.createTextNode(hasRovo ? 'New activity = appended events · Snapshot changed = saved revision' : 'New activity = recent transcript updates'));
  for (const agent of new Set(snapshot.roots.map(root => root.agent))) {
    const roots = snapshot.roots.filter(root => root.agent === agent);
    const count = units.filter(s => s.agent === agent).length;
    const button = element('button', `nav ${!overview && provider === agent ? 'selected' : ''}`);
    button.dataset.provider = agent;
    button.title = [count + ' ' + listMode, ...roots.map(root => root.path)].join(' · ');
    button.append(element('span', `provider-icon ${agent}`, providerIcon(agent)), document.createTextNode(providerName(agent)), element('b', '', count));
    $('sources').append(button);
    for (const root of roots) {
      const status = root.status === 'missing' ? 'not found' : root.status;
      const text = roots.length > 1 ? folderName(root) + ' · ' + status :
        status === 'watching' ? 'Watching local files' : status;
      const state = element('div', 'root-state ' + root.status, text);
      state.title = root.path;
      $('sources').append(state);
      if (agent === 'copilot' && root.coverage) $('sources').append(element('div','root-state copilot-coverage',root.coverage));
    }
  }
  document.querySelector('[data-provider="all"]').classList.toggle('selected', !overview && provider === 'all');
}

function countLabel(count, label) { return `${count} ${label}${count === 1 ? '' : 's'}`; }
function renderList() {
  const grouped = listMode === 'conversations';
  if (overview) {
    // No detail fetches or sorting the hidden conversation list on every poll.
    attention.update(inventory, [], true, connected, '', snapshot.sessions, snapshot.desktop_reviews);
    work.update(inventory, connected, attention.pendingCount);
    $('total-count').textContent = grouped ? inventory.conversations.length : snapshot.sessions.length;
    renderSources();
    return;
  }
  const rows = grouped ? visibleConversations(inventory.conversations, provider, $('search').value, $('window').value) : visibleSessions(snapshot.sessions, provider, $('search').value, $('window').value);
  const scope = [provider === 'all' ? 'All providers' : providerName(provider), $('window').selectedOptions[0].textContent];
  if ($('search').value.trim()) scope.push('Search applied');
  attention.update(inventory, rows, grouped, connected, scope.join(' · '), snapshot.sessions, snapshot.desktop_reviews);
  const ownsSelection = row => grouped ? row.members.some(s => s.id === selected) : row.id === selected;
  const activityFor = row => grouped ? conversationActivity(row,connected) : sessionActivity(row,connected);
  $('total-count').textContent = grouped ? inventory.conversations.length : snapshot.sessions.length;
  $('all-label').textContent = grouped ? 'All conversations' : 'All sources';
  $('page-title').textContent = grouped ? 'Conversations' : 'All sources';
  $('page-description').textContent = grouped ? 'Main conversations, with child agents grouped inside.' : 'Individual transcript files, including child agents and duplicate exports.';
  $('recent-count').textContent = connected ? (grouped ? visibleConversations(inventory.conversations,'all','','updates').length : visibleSessions(snapshot.sessions,'all','','updates').length) : '—';
  $('recent-label').textContent = `${grouped ? 'conversations' : 'sources'} with recent changes · 2 min`;
  $('visible-count').textContent = `${rows.length} ${grouped ? (rows.length === 1 ? 'conversation' : 'conversations') : (rows.length === 1 ? 'source' : 'sources')}`;
  $('inventory-note').textContent = grouped ? `${countLabel(inventory.conversations.length, 'conversation')} from ${countLabel(snapshot.sessions.length, 'source')} · children grouped by recorded IDs` : `${snapshot.sessions.length} transcript files · source rows can belong to the same conversation`;
  $('list-foot').textContent = grouped ? 'Sorted by activity across the whole conversation' : 'Sorted by source activity · updated every second';
  renderSources();
  const signature = JSON.stringify([rows, selected, listMode, connected, rows.map(row => activityFor(row).kind), Math.floor(Date.now()/60000)]);
  if (signature === lastRows) return;
  lastRows = signature;
  const focusedID = document.activeElement?.dataset.row;
  const scroll = $('session-list').scrollTop;
  $('session-list').replaceChildren();
  if (!rows.length) $('session-list').append(element('div', 'empty-list', $('window').value === 'updates' ? 'No recent transcript changes observed in the last 2 minutes. Use your agent, or choose Last 24 hours.' : snapshot.sessions.length ? 'No matches. Try All history or clear your search.' : 'Discovering session files… Check source diagnostics if this stays empty.'));
  for (const s of rows) {
    const source = grouped ? s.primary : s;
    const row = element('button', `session-row ${ownsSelection(s) ? 'active' : ''}`);
    row.dataset.row = s.id; row.dataset.session = source.id;
    if (grouped) row.dataset.conversation = s.id;
    row.setAttribute('aria-pressed', String(ownsSelection(s)));
    const top = element('div', 'row-top');
    const title = element('span', 'row-title', grouped ? s.title : source.title || `${source.context?.parent_thread_id ? 'Child source' : 'Source'} ${shortID(source.session_id || source.id)}`);
    title.title = titleSourceLabel(grouped ? s.title_source : (source.title ? (source.title_source || 'request') : ''));
    top.append(element('span', `provider-icon ${s.agent}`, providerIcon(s.agent)), title, element('time', 'row-time', age(s.last_activity)));
    const bottom = element('div', 'row-bottom');
    const activity = activityFor(s);
    const activityBadge = element('span', `activity-label activity-${activity.kind}`, activity.label); activityBadge.title = activity.detail;
    bottom.append(activityBadge);
    if (grouped) {
      bottom.append(element('span', '', `${s.source_count} ${s.source_count === 1 ? 'source' : 'sources'}${s.child_count ? ` · ${countLabel(s.child_count, 'child source')}` : ''}`));
      if (s.main_missing) bottom.append(element('span', 'row-problem', 'Main source unavailable'));
      if (s.agent !== 'rovo' && s.members.some(member => member.id === selected) && selected !== s.primary.id) bottom.append(element('span', '', 'Viewing an agent in this conversation'));
    } else if (source.context?.parent_thread_id) bottom.append(element('span', '', `Child of ${shortID(source.context.parent_thread_id)}`));
    else if (source.live_count) bottom.append(element('span', '', `${source.live_count} new events`));
    if (source.agent === 'rovo' && (!grouped || s.source_count === 1)) {
      const folder = element('span', '', rovoFolder(source));
      folder.title = source.path;
      bottom.append(folder);
    }
    row.append(top, element('div', 'row-sub', `${s.project || 'Project unknown'} · ${shortID(grouped ? s.conversation_id : source.session_id || source.id)}`), bottom);
    $('session-list').append(row);
    if (focusedID === s.id) row.focus({preventScroll: true});
  }
  $('session-list').scrollTop = scroll;
  // A filter must not leave an unrelated, hidden selection in the detail pane.
  if (!rows.some(ownsSelection)) {
    if (rows.length && allowDefaultSelection) { if (grouped) selectConversation(rows[0]); else selectSession(rows[0].id); }
    else { reveal.hide(); inspector.close(); selected = ''; outline.update('', false); historyController?.abort(); historyVersion++; $('empty-detail').hidden = false; $('selected-detail').hidden = true; workspace.refresh(); }
  }
}

function selectConversation(conversation) {
  // Multi-source families open the overview, so an active child's updates
  // are not hidden behind a quiet main transcript.
  selectSession(conversation.primary.id, !['copilot','rovo'].includes(conversation.primary.agent) && (conversation.source_count > 1 || conversation.main_missing) ? 'agents' : undefined);
}

function renderHeading() {
  reveal.refresh();
  workspace.refresh();
  const s = session(); if (!s) return;
  // A jump belongs to the History view that initiated it.
  if (locatingOutlineEntry && mode !== 'history') {
    historyVersion++;
    historyController.abort();
    locatingOutlineEntry = false;
    historyLoading = false;
    searchProgress = '';
  }
  $('empty-detail').hidden = true; $('selected-detail').hidden = false;
  $('selected-detail').classList.toggle('tree-view', mode === 'agents');
  const isSnapshot = s.capture_mode === 'snapshot_observation';
  $('detail-provider').textContent = providerName(s.agent).toUpperCase();
  $('detail-project').textContent = s.project;
  $('detail-id').textContent = s.session_id || 'Session identity pending';
  const changed = $('failure-changed');
  if (changed && currentHistory?.failureIndex?.target !== snapshot.sessions.find(row => row.id === selected)?.menu_target) {
    changed.hidden = false;
    $('failure-review')?.remove();
  }
  const activity = sessionActivity(s, connected);
  $('detail-status').textContent = activity.label;
  $('detail-status').className = `badge activity-${activity.kind}`;
  $('detail-status').title = activity.detail;
  $('activity-hint').textContent = activity.kind === 'new' ? `New transcript activity observed ${age(s.last_update_at)}. ${mode === 'live' ? 'Following new events.' : 'Open Live activity to follow along.'} Process state remains unknown.` : activity.detail;
  if (isSnapshot && s.source_metadata) $('activity-hint').textContent += ` Title/workspace metadata: ${s.source_metadata.status}; read separately from the snapshot.`;
  $('detail-directory').textContent = s.directory || 'Not recorded by provider';
  $('detail-path').textContent = s.path;
  $('live-count').textContent = isSnapshot ? s.snapshot_count || 0 : s.live_count;
  $('live-label').textContent = isSnapshot ? 'Latest snapshot' : 'Live activity';
  $('agents-tab').hidden = s.agent === 'rovo' || s.agent === 'copilot';
  $('failure-tree-open').hidden = mode !== 'agents' || !['codex','claude'].includes(s.agent);
  $('verification-open').hidden = !supportsVerification(s);
  const resumeCmd = resumeCommand(s);
  $('copy-resume').hidden = !resumeCmd;
  $('copy-resume').dataset.command = resumeCmd;
  $('copy-resume').title = resumeCmd ? `Copy: ${resumeCmd}` : '';
  $('search-session').hidden = isSnapshot;
  $('export-investigation').textContent = isSnapshot ? 'Export current window (redacted)' : 'Export redacted evidence';
  $('export-investigation').title = isSnapshot ? 'Export the current saved recent window; it may differ from this historical page. Content, metadata and paths are omitted.' : 'Download structural evidence with content removed and identifiers aliased';
  $('trace-search').placeholder = isSnapshot ? 'Filter this snapshot window' : 'Find in this trace';
  $('history-tab').classList.toggle('active', mode === 'history');
  $('files-tab').classList.toggle('active', mode === 'files');
  $('live-tab').classList.toggle('active', mode === 'live');
  $('refresh-history').hidden = mode !== 'history' && mode !== 'files';
  $('metrics-tab').classList.toggle('active', mode === 'metrics');
  $('agents-tab').classList.toggle('active', mode === 'agents');
  $('trace-filters').hidden = mode === 'metrics' || mode === 'agents' || mode === 'files';
  outline.update(selected, mode === 'history' && snapshot.include_content && !isSnapshot && s.agent !== 'copilot', s.generation);
  $('clear-session-search').hidden = !Object.keys(historyQuery).length;
  $('clear-session-search').textContent = historyQuery.anchor ? 'Show from beginning' : 'Clear session search';
  $('cancel-history').hidden = !historyLoading;
  renderFamily();
}

// Inventory and paged history are independent reads. Keep the original
// summary through paging and never identify a particular row by time alone.
function failureIndex() {
  const source = snapshot.sessions.find(s => s.id === selected);
  if (!supportsVerification(source) || source.status !== 'watching') return;
  const m = source.metrics;
  if (!Number.isSafeInteger(m?.failure_evidence)) return;
  return {target:source.menu_target, count:m.failure_evidence, last:failureLabel(m)};
}

function failureOverview(page, entries) {
  const header = element('section', 'failure-overview');
  const index = page.failureIndex;
  const title = element('div', 'failure-index');
  title.append(element('strong', '', countLabel(index.count, 'indexed failure') + ' at search start'));
  if (index.count) title.append(element('span', '', 'Last in source order · ' + index.last));
  const changed = element('div', 'failure-changed', 'The source changed. Refresh to read it again.');
  changed.id = 'failure-changed';
  changed.setAttribute('role', 'status');
  changed.hidden = !page.owner_conflict && index.target === snapshot.sessions.find(s => s.id === selected)?.menu_target;
  if (changed.hidden) attention.addControl(title, index.target);
  header.append(title, changed);
  const more = page.next_cursor ? 'More pages available' : 'End of read';
  header.append(element('div', 'failure-page', 'Page ' + page.page + ' · ' + entries.length + ' shown in source order · ' + more));
  if (entries.some(e => e.kind === 'tool.result')) {
    header.append(element('div', '', snapshot.include_content
      ? 'Expand a failure and choose What happened next to inspect retries, delegation and later replies.'
      : 'Retry unknown until you check What happened next. Tool inputs stay hidden.'));
  }
  return header;
}

function failedToolSummary(e) {
  const row = element('summary', 'failure-summary');
  const outcome = e.outcome;
  const reason = outcome?.exit_code != null ? 'Exit ' + outcome.exit_code :
    outcome?.basis === 'native_is_error' ? 'Native error flag' : 'Recorded error';
  const paired = e.correlation_status === 'paired' && e.request;
  row.append(element('strong', '', e.tool || 'Tool result'), element('span', 'failure-reason', reason),
    element('span', '', paired ? 'Request matched' : 'Request unconfirmed'),
    element('time', '', failureTime(e.time_status === 'source' ? e.time : '')));
  if (e.duration_ms != null) row.append(element('span', '', e.duration_ms + ' ms recorded gap'));
  return row;
}

function renderTimeline(force = false) {
  renderHeading();
  const text = $('trace-search').value;
  // The server already matched the submitted text. Only preview subsequent edits locally.
  const pageFilter = mode === 'history' && text === currentHistory?.submittedText ? '' : text;
  const original = mode === 'history' ? currentHistory?.events || [] : currentLive;
  const entries = filterEvents(participant ? original.filter(e => e.participant === participant) : original, $('event-type').value, pageFilter);
  const signature = JSON.stringify([selected, mode, entries, currentHistory?.read_at, currentHistory?.error, historyLoading, historyError, searchProgress, historyQuery, session()?.snapshot_revision, session()?.status, mode === 'metrics' ? session()?.metrics : null, mode === 'files' ? filesState : null, mode === 'agents' ? [currentTree, connected, currentTree?.sessions?.map(s => sessionActivity(s, connected).kind)] : null]);
  if (!force && signature === lastTimeline) return;
  lastTimeline = signature;
  const pane = $('timeline');
  const atBottom = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 70;
  const scroll = pane.scrollTop;
  const treeExpansion = new Map([...pane.querySelectorAll('details[data-key]')].map(x => [x.dataset.key, x.open]));
  const restoreExpansion = () => { for (const node of pane.querySelectorAll('details[data-key]')) if (treeExpansion.has(node.dataset.key)) node.open = treeExpansion.get(node.dataset.key); };
  const focused = document.activeElement;
  const pageFocus = ['next-history','previous-history'].includes(focused.id) ? focused.id : '';
  const focusedTreeKey = pane.contains(focused) ? focused.closest('details')?.dataset.key : null;
  const focusedTreeAction = focused.classList?.contains('tree-open') ? ':scope > .tree-body > .tree-open' :
    focused.classList?.contains('tree-tools') ? ':scope > .tree-body > .tree-tools' : ':scope > summary';
  pane.replaceChildren();
  inspector.reset(entries, selected, mode);
  if (mode === 'agents') {
    renderAgentTree(pane, treeExpansion); restoreExpansion(); pane.scrollTop = force ? 0 : scroll;
    if (focusedTreeKey) [...pane.querySelectorAll('details[data-key]')].find(node => node.dataset.key === focusedTreeKey)?.querySelector(focusedTreeAction)?.focus({preventScroll:true});
    return;
  }
  if (mode === 'metrics') { renderMetrics(pane); pane.scrollTop = force ? 0 : scroll; return; }
  if (mode === 'files') {
    $('view-note').textContent = 'Edited files extracted from recorded tool calls (Edit, Write, MultiEdit, NotebookEdit, apply_patch) across this source.';
    renderFilesView(pane, filesState, {
      provenance,
      onJumpToCall: call => searchSession({call, kind: 'tool.requested'}),
    });
    restoreExpansion();
    pane.scrollTop = force ? 0 : scroll;
    return;
  }
  const failures = mode === 'history' && currentHistory?.failureIndex;
  if (mode === 'history') {
    const omitted = Object.values(currentHistory?.diagnostic_counts || {}).reduce((a,b) => a+b, 0);
    const historyTitle = currentHistory?.query?.anchor ? 'History from outline selection' : `History page ${currentHistory?.page}`;
    $('view-note').textContent = !currentHistory ? (historyError ? 'History could not be read. Use Refresh history to retry.' : 'Reading history…') : currentHistory.error || `${historyTitle} · ${entries.length} displayed events · ${omitted} diagnostics in this page scan. ${currentHistory.next_cursor ? 'More history available below.' : 'Reached the initial file boundary.'} ${currentHistory.searching ? `Session search: ${currentHistory.scanned} records scanned; matching events in source order. A following reply is chronology, not acknowledgement.` : 'Filters apply to this page. Press Enter in the search field or choose Search session to search the whole trace.'}`;
    if (currentHistory?.query?.kind === 'recorded-failures') {
      if (failures) $('view-note').textContent = 'Scanned ' + number(currentHistory.scanned) + ' records · ' + omitted + ' diagnostics on this page.';
      $('view-note').textContent += ' Counted failures only. Inherited and replayed records are excluded.';
      if (!currentHistory.events.length && !historyLoading) {
        $('view-note').textContent += ' No matching records. The source may have changed since indexing.';
      }
    }
    if (searchProgress) $('view-note').textContent += ` ${searchProgress}`;
  } else {
    $('view-note').textContent = `Activity observed since ${new Date(snapshot.started_at).toLocaleTimeString()} · latest ${entries.length} retained events. New files include their existing records; source replacements start a fresh timeline.`;
  }
  const coverage = mode === 'history' ? currentHistory?.snapshot_coverage : session()?.snapshot_coverage;
  if (coverage) {
    $('view-note').textContent = `${mode === 'history' ? 'Saved snapshot window' : 'Latest accepted snapshot'} · ${entries.length} displayed events · ${coverage.omitted_before} earlier and ${coverage.omitted_after} later parts omitted · ${coverage.excluded_private_parts} private parts excluded. These are saved records, not newly executed actions. Pairing covers this window only. Filters apply to this page.`;
    if (mode === 'live' && session()?.snapshot_evicted) $('view-note').textContent += ` ${session().snapshot_evicted} events evicted by the shared display budget; open History to read the window again.`;
    if (mode === 'history' && currentHistory.source.revision !== session()?.snapshot_revision) $('view-note').textContent += ' A newer snapshot is available; Refresh to update this page.';
  }
  if (mode === 'history' && historyError) { const error=element('p','tree-caution',historyError);error.setAttribute('role','alert');pane.append(error); }
  if (failures) pane.append(failureOverview(currentHistory, entries));
  const followupQuery = mode === 'history' && (currentHistory?.query?.child ? currentHistory.query : historyQuery.child ? historyQuery : null);
  if (followupQuery) {
    const info = element('div', 'parent-followup');
    info.append(element('h3', '', 'Parent follow-up'), element('p', 'muted', 'The matching child answer and up to three following parent actions. This is chronology, not proof the parent used the answer.'));
    const matching = element('details', 'provenance');
    matching.append(element('summary', '', 'Matching and coverage'), element('p', '', 'Matches the exact full answer and recorded child identity in a Codex agent message or a Claude foreground/background return. Codex FINAL_ANSWER headers must agree with the recorded participants. Claude foreground returns require a paired Agent/Task call and agreement between completion metadata and returned text. Background returns require a native completion notification linked to a previously paired launch for that child; launch acknowledgements and user-written lookalikes are not answers. The original return remains visible. Stops at another incoming message, turn boundary, compaction or unreadable record; there may be no following action. Identical answers can match multiple returns, so no unique emission is inferred.'));
    info.append(matching);
    const child = snapshot.sessions.find(s => s.id === followupQuery.child);
    if (child) info.append(evidenceButton('Back to child answer', child, {answer:followupQuery.answer}));
    pane.append(info);
  }
  if (!entries.length) pane.append(element('p', 'muted', followupQuery && currentHistory && !historyLoading && !historyError ? 'No matching child return or continuation on this page. Missing, transformed, split or unsupported returns cannot be linked. Continue with Next page when available; an empty completed search does not prove the parent ignored the answer.' : $('event-type').value !== 'all' || $('trace-search').value ? 'No events match these trace filters.' : mode === 'history' ? (!currentHistory ? (historyError ? 'Use Refresh history to retry.' : 'Loading conversation…') : currentHistory.error ? 'Use Refresh history to retry.' : 'No displayable events on this page. Continue with Next page when available.') : session()?.capture_mode === 'snapshot_observation' ? 'The accepted snapshot has no displayable records. History can reread the current saved window.' : 'Waiting for new activity. Send a message in your agent to see updates here. Earlier messages are available under History.'));
  if (session()?.agent === 'copilot') {
    $('view-note').textContent += ' Copilot events use recorded participant IDs. A lifecycle marker alone cannot identify the child.';
  }
  for (const [index, e] of entries.entries()) {
    if (e.participant && e.participant !== entries[index-1]?.participant) {
      pane.append(element('div','copilot-lane',participantLabel(e.participant,e.native_agent_id)));
    }
    if (e.checkpoint_replay) pane.append(element('div','tree-caution','Checkpoint replay · excluded from pairing and metrics'));
    if (e.kind.startsWith('subagent.')) {
      const card = element('article','event');
      card.append(element('h3','',e.kind.replace('subagent.', 'Delegation ') + ' · ' + eventTime(e)),
        element('p','muted','Delegation call ID · ' + e.call_id + '. Participant lineage unavailable.'),provenance(e));
      pane.append(card);
      continue;
    }
    if (e.followup_role) pane.append(element('div', 'payload-label', e.followup_role === 'child_return' ? 'Matching child answer recorded in parent source' : 'Following parent activity · chronology only'));
    if (e.followup_role === 'child_return') {
      const card = element('details', 'tool tool-result child-return'); card.dataset.key = `return:${selected}:${e.id}`;
      card.append(element('summary', '', `Child answer recorded in parent · ${eventTime(e)}`), element('pre', 'tree-content', e.kind === 'tool.result' ? prettyContent(e.content) : e.content));
      appendEvidence(card, e); card.append(provenance(e)); pane.append(card); continue;
    }
    if (e.kind.startsWith('turn.')) { pane.append(element('div', 'turn', `${e.kind.replace('turn.', 'Turn ')} · ${eventTime(e)}`)); continue; }
    if (e.kind.startsWith('tool.')) {
      const details = element('details', `tool ${e.kind === 'tool.requested' ? 'tool-request' : e.kind === 'tool.started' ? 'tool-started' : 'tool-result'} ${e.error ? 'error' : ''}`);
      details.dataset.key = `${selected}:${mode}:${e.id || e.sequence || index}`;
      details.dataset.callID=e.call_id || '';details.dataset.kind=e.kind;
      if (e.failure_anchor) {
        details.id = `outline-${e.failure_anchor}`;
        details.tabIndex = -1;
      }
      details.open = treeExpansion.get(details.dataset.key) || false;
      if (failures) details.classList.add('failure-card');
      const formattedReq = e.kind === 'tool.requested' ? formatToolRequest(e) : null;
      const formattedRes = e.kind === 'tool.result' ? formatToolResult(e) : null;
      const summary = failures ? failedToolSummary(e) : (() => {
        const sEl = element('summary', '');
        const prefix = e.kind === 'tool.requested' ? '↗ Tool call' : e.kind === 'tool.started' ? 'Tool execution started' : '↙ Tool result';
        sEl.append(document.createTextNode(`${prefix} · ${e.tool || e.call_id || 'tool'}`));
        if (formattedReq?.summaryHint) {
          sEl.append(element('span', 'tool-summary-hint', `· ${formattedReq.summaryHint}`));
        }
        if (formattedRes?.exitCode != null) {
          sEl.append(document.createTextNode(' '), element('span', `pill ${formattedRes.exitCode === 0 && !e.error ? 'pill-ok' : 'pill-fail'}`, `exit ${formattedRes.exitCode}`));
        } else if (e.error) {
          sEl.append(document.createTextNode(' '), element('span', 'pill pill-fail', 'error'));
        }
        if (e.duration_ms != null) sEl.append(document.createTextNode(` · ${e.duration_ms} ms`));
        return sEl;
      })();
      const hidden = !$('reveal-open').hidden ? 'Payload hidden. Choose Reveal session content to inspect this source.' :
        failures ? 'Payload hidden. Run agentview serve --include-content separately to inspect it.' :
        'Payload hidden. Restart with --include-content to inspect it.';
      details.append(summary);
      if (mode === 'history') trail.addAction(details, e);
      if (!e.captured) {
        details.append(element('div', 'payload-label', e.kind === 'tool.requested' ? 'Input payload' : e.kind === 'tool.started' ? 'Execution arguments' : 'Recorded result'),
          element('pre', '', hidden));
      } else if (formattedReq?.kind === 'shell') {
        const bar = element('div', 'tool-cmd-bar');
        bar.append(element('span', '', 'Command'), element('span', 'mono', formattedReq.workdir || ''));
        details.append(bar, element('pre', 'tool-cmd-code', formattedReq.command));
        const rawToggle = element('details', 'tool-raw-toggle');
        rawToggle.dataset.key = `raw:${details.dataset.key}`;
        rawToggle.append(element('summary', '', 'Raw JSON'), element('pre', '', prettyContent(formattedReq.raw)));
        details.append(rawToggle);
      } else if (formattedReq?.kind === 'edit') {
        for (const edit of formattedReq.edits) {
          const bar = element('div', 'tool-cmd-bar');
          bar.append(element('span', '', `${edit.tool} · ${edit.op}`), element('span', 'mono', edit.displayPath));
          details.append(bar);
          if (edit.lines.length) details.append(renderDiffBlock(edit.lines));
        }
        const rawToggle = element('details', 'tool-raw-toggle');
        rawToggle.dataset.key = `raw:${details.dataset.key}`;
        rawToggle.append(element('summary', '', 'Raw JSON'), element('pre', '', prettyContent(formattedReq.raw)));
        details.append(rawToggle);
      } else if (formattedRes) {
        details.append(element('div', 'payload-label', 'Recorded result'), renderOutputBlock(formattedRes.output));
        if (formattedRes.isStructuredJSON) {
          const rawToggle = element('details', 'tool-raw-toggle');
          rawToggle.dataset.key = `raw:${details.dataset.key}`;
          rawToggle.append(element('summary', '', 'Raw JSON'), element('pre', '', prettyContent(formattedRes.raw)));
          details.append(rawToggle);
        }
      } else {
        details.append(element('div', 'payload-label', e.kind === 'tool.requested' ? 'Input payload' : e.kind === 'tool.started' ? 'Execution arguments' : 'Recorded result'),
          element('pre', '', prettyContent(e.content)));
      }
      if (e.coordination) {
        const target = resolveTarget(snapshot.sessions, session(), e.coordination.target);
        const row = element('div', 'coordination', `Coordination request · ${e.coordination.operation}${e.coordination.target ? ` → ${e.coordination.target}` : ''}. Delivery is not established by this call.`);
        if (target) { const button = element('button', 'agent-node', 'Open recipient'); button.onclick = () => navigateAgent(target.id); row.append(button); }
        else if (e.coordination.target) row.append(element('span', 'muted', ' Recipient not uniquely identified in observed sources.'));
        details.append(row);
      }
      appendEvidence(details, e, session(), {review:!!failures});
      details.append(provenance(e));
      if (e.clipped) details.append(element('p', 'clipped', 'Display limited to 8 KiB.'));
      pane.append(inspector.row(e, details)); continue;
    }
    if (!e.kind.startsWith('message.')) {
      const card = element('article', failures ? 'event failure-card' : 'event');
      const title = failures ? failureLabel({last_failure_kind:e.kind, last_failure_at:e.time_status === 'source' ? e.time : ''}) : e.kind;
      card.append(element('h3', '', title));
      if (mode === 'history') trail.addAction(card, e);
      card.append(element('p', '', e.detail || e.communication?.evidence || ''),
        element('pre', '', e.captured ? prettyContent(e.content) : 'Content not captured'));
      appendEvidence(card, e);
      card.append(provenance(e));
      pane.append(card);
      continue;
    }
    const isUser = e.kind === 'message.user';
    const article = element('article', `event ${isUser ? 'user' : 'assistant'}`), meta = element('div', 'event-meta');
    meta.append(element('span', 'event-icon', isUser ? 'U' : 'A'), element('strong', '', isUser ? (e.native_agent_id && e.participant ? 'User message' : 'You') : session()?.agent === 'claude' ? 'Claude' : providerName(session()?.agent)), element('time', '', eventTime(e)));
    if (isUser && e.prompt_anchor) {
      article.id = `outline-${e.prompt_anchor}`;
      article.tabIndex = -1;
    }
    article.append(meta, element('div', 'event-content', e.captured ? e.content :
      !$('reveal-open').hidden ? 'Message hidden. Choose Reveal session content to read messages.' :
      'Message content hidden. Restart with --include-content to read messages.'));
    appendEvidence(article, e);
    article.append(provenance(e));
    if (e.clipped) article.append(element('p', 'clipped', 'Display limited to 8 KiB.'));
    pane.append(article);
  }
  if (mode === 'history' && currentHistory && !currentHistory.error) {
    const nav = element('div', 'history-navigation');
    if (currentHistory.snapshot_coverage) {
      if (historyRecovery !== 'refresh') for (const [label, cursor, id] of [['Earlier page',currentHistory.previous_cursor,'previous-history'],['Later page',currentHistory.next_cursor,'next-history']]) {
        if (!cursor) continue;
        const b = element('button','agent-node',label); b.id=id;b.setAttribute('aria-disabled',String(historyLoading));
        b.onclick=()=>{if(!historyLoading)loadHistory(cursor);};nav.append(b);
      }
    } else if (previousPages.length) {
      const b = element('button','agent-node','Previous page'); b.id='previous-history';b.setAttribute('aria-disabled',String(historyLoading));
      b.onclick=()=>{if(historyLoading)return;historyError='';forwardPages.push(currentHistory);currentHistory=previousPages.pop();renderTimeline(true);};nav.append(b);
    }
    if (!currentHistory.snapshot_coverage && currentHistory.next_cursor && (historyRecovery !== 'refresh' || forwardPages.length)) {
      const b=element('button','agent-node','Next page'); b.id='next-history';b.setAttribute('aria-disabled',String(historyLoading));
      b.onclick=()=>{if(historyLoading)return;if(forwardPages.length){historyError='';previousPages.push(currentHistory);currentHistory=forwardPages.pop();renderTimeline(true);}else loadHistory(currentHistory.next_cursor);};nav.append(b);
    }
    const coverage=element('details','provenance'); coverage.append(element('summary','','History coverage'),element('p','',currentHistory.coverage),element('pre','',JSON.stringify(currentHistory.diagnostic_counts,null,2)));
    pane.append(nav,coverage);
  }
  restoreExpansion();
  inspector.sync();
  if (pageFocus) {
    const target=$(pageFocus) || $('previous-history') || $('next-history') || $('refresh-history');
    target.tabIndex=target.tagName==='BUTTON' ? 0 : -1;target.focus({preventScroll:true});
  }
  if (force && mode === 'history') pane.scrollTop = 0; else if (force || (mode === 'live' && atBottom)) pane.scrollTop = pane.scrollHeight; else pane.scrollTop = scroll;
}

async function loadHistory(cursor = '', outlineAnchor = '') {
  if (typeof cursor !== 'string') cursor = '';
  const old = currentHistory;
  const query = outlineAnchor ? {anchor: outlineAnchor} : historyQuery;
  const index = cursor ? old?.failureIndex : query.kind === 'recorded-failures' ? failureIndex() : undefined;
  const previousRecovery = historyRecovery;
  let advanced = false;
  const pageFocus = ['next-history','previous-history'].includes(document.activeElement.id) ? document.activeElement.id : '';
  historyController?.abort(); historyController = new AbortController();
  const version = ++historyVersion, id = selected;
  locatingOutlineEntry = Boolean(outlineAnchor);
  historyLoading = true; historyError = ''; historyRecovery = ''; searchProgress = outlineAnchor ? 'Finding the selected record…' : ''; renderTimeline();
  try {
    const diagnostics = {};
    let value, next = cursor;
    do {
      const params = new URLSearchParams({id, ...(next ? {cursor:next} : query)});
      value = await api(`/api/history?${params}`, historyController.signal);
      if (version !== historyVersion || id !== selected) return;
      for (const [kind,count] of Object.entries(value.diagnostic_counts || {})) diagnostics[kind] = (diagnostics[kind] || 0) + count;
      next = value.next_cursor;
      searchProgress = value.searching ? `Scanned ${value.scanned} records…` : '';
      if (value.searching && !value.events.length && next) { advanced = true; renderTimeline(); }
    } while (value.searching && !value.events.length && next);
    value.diagnostic_counts = diagnostics;
    if (version !== historyVersion || id !== selected) return;
    if (cursor && old && !value.snapshot_coverage) { previousPages.push(old); if(previousPages.length>8)previousPages.shift(); }
    if (!cursor) { previousPages=[]; forwardPages=[]; }
    if (outlineAnchor) {
      historyQuery = query;
      $('event-type').value = 'all';
      $('trace-search').value = '';
    }
    currentHistory = {...value, failureIndex:index, submittedText: query.query};
  } catch (error) {
    if (version !== historyVersion || id !== selected) return;
    if (error.name === 'AbortError') error = new Error('Read canceled.');
    if (query.anchor && error.recovery === 'refresh') outline.reset();
    historyError = `${error.message.trim()} Your current history page is preserved.`;
    if (outlineAnchor) {
      historyRecovery = previousRecovery;
    } else {
      historyRecovery = error.recovery === 'refresh' || !cursor || advanced ? 'refresh' : 'retry';
      historyError += historyRecovery === 'refresh' ? ' Use Refresh history to start a new read.' : ' Retry with Next page.';
    }
  } finally {
    if (version === historyVersion && id === selected) {
      locatingOutlineEntry = false;
      historyLoading = false; searchProgress = '';
      if (mode === 'history') {
        renderTimeline(!outlineAnchor || !historyError);
        const target = !historyError && outlineAnchor && $(`outline-${outlineAnchor}`);
        if (target) {
          if (target.matches('details.tool-result')) {
            target.open = true;
            const request = target.querySelector('details.paired-request');
            if (request) request.open = true;
          }
          target.focus({preventScroll: true});
          target.scrollIntoView({block: 'start', behavior: 'instant'});
        } else if (pageFocus && (document.activeElement === document.body || document.activeElement.id === pageFocus)) {
          const target=$(pageFocus) || $('previous-history') || $('next-history') || $('refresh-history');
          target.tabIndex=target.tagName==='BUTTON' ? 0 : -1;target.focus({preventScroll:true});
        }
      }
    }
  }
}

// Resolve once, after all relevant roots have reported. A second Rovo store
// may still be loading even when the first has already produced a match.
function openSessionLink({agent, id}) {
  const indexing = snapshot.desktop_indexing || {};
  if (agent ? indexing[agent] : Object.keys(indexing).length) {
    notice(`Looking for your session. Indexing ${agent ? providerName(agent) : 'all providers'}… ${snapshot.sessions.length} sources found so far. Select a session to stop waiting.`);
    return;
  }
  sessionLink = null;
  provider = agent || 'all';
  $('window').value = 'all';
  $('search').value = '';
  const matches = snapshot.sessions.filter(s => s.session_id === id && (!agent || agent === s.agent));
  if (matches.length === 1) {
    selectSession(matches[0].id, 'history');
    return;
  }
  // Keep all copies visible, including same-ID files in both Rovo stores.
  // A fuzzy search hit is never a reason to open a different transcript.
  listMode = $('inventory-view').value = 'sources';
  $('search').value = id;
  notice(matches.length ? 'Multiple sources have this exact session ID. Choose the intended source from All sources.' :
    'No exact session ID found in the local inventory. Check the provider, ID and watched folders.');
}

function openMenuFailure() {
  provider = 'all'; $('window').value = 'all'; $('search').value = '';
  const targets = fragment.getAll('failure');
  const matches = targets.length === 1 && /^[a-f0-9]{32}$/.test(targets[0])
    ? snapshot.sessions.filter(s => s.menu_target === targets[0]) : [];
  if (matches.length !== 1 || !(matches[0].metrics?.failure_evidence > 0)) {
    notice('This failure link is invalid or out of date. Open Needs attention or select a conversation.');
    return;
  }
  selectSession(matches[0].id, 'history', true);
  $('event-type').focus();
}

function selectSession(id, view, recordedFailures = false) {
  setOverview(false);
  sessionLink = null;
  if (id !== selected) reveal.hide();
  inspector.close();
  allowDefaultSelection = true;
  participant = '';
  previousPages=[];forwardPages=[];historyLoading=false;historyError='';historyRecovery='';historyQuery={};searchProgress='';notice('');notice('','live');
  selected = id; mode = view || (mode === 'live' || $('window').value === 'updates' ? 'live' : 'history'); currentLive = []; lastTimeline = ''; currentHistory = null; detailedSession = null; currentTree = null;
  historyController?.abort(); historyVersion++;
  filesController?.abort(); filesVersion++;
  filesState = {loading: false, error: '', progress: '', noContent: false, result: null, limited: false, sourceID: ''};
  $('event-type').value = recordedFailures ? 'failures' : 'all';
  $('trace-search').value = '';
  // Saved snapshots use the visible window. Transcript searches span pages.
  if (recordedFailures && session()?.capture_mode !== 'snapshot_observation') {
    $('event-type').value = 'recorded-failures';
    historyQuery = {kind:'recorded-failures', query:''};
  }
  renderList(); renderTimeline(true);
  if (mode === 'history') loadHistory(); else if (mode === 'files') loadFiles(); else if (mode === 'agents') loadAgentTree(); else loadLive().catch(error => notice(error.message, 'live'));
}

function renderAgentTree(pane, expansion) {
  if (session()?.agent === 'rovo') {
    $('view-note').textContent = 'Rovo relationship evidence is unavailable.';
    pane.append(element('p','muted','Fork metadata does not establish a spawned-agent relationship. Rovo sessions remain independent until native lineage can be validated.'));return;
  }
  $('view-note').textContent = 'Recorded parent → child links and tool counts per source. Latest replies can be progress updates. Group membership alone cannot identify a parent.';
  if (!currentTree || currentTree.error) { pane.append(element('p', 'muted', currentTree?.error || 'Loading agent relationships and message excerpts…')); return; }
  if (currentTree.limited) pane.append(element('p', 'notice', 'Showing at most 100 related sources. Some parents or children may be outside this view.'));
  if (!snapshot.include_content) pane.append(element('p', 'muted', !$('reveal-open').hidden ?
    'Reveal session content applies to the selected source only. Open another agent to inspect its records.' :
    'Start with --include-content to see recorded requests and replies.'));
  const list = element('ul', 'agent-tree'); list.setAttribute('aria-label', 'Agent relationships');
  const preview = (entry, fallback) => entry?.content ? prettyContent(entry.content) : fallback;
  // Resolve each result once, even when its parent has many children. A
  // truncated tree cannot establish uniqueness without the source inventory.
  const linksByChild = new Map();
  const candidates = currentTree.limited ? snapshot.sessions : currentTree.sessions;
  for (const parent of currentTree.sessions) {
    for (const link of parent.delegations || []) {
      const [child] = linkedChildren(candidates, parent, link.result);
      if (!child) continue;
      if (!linksByChild.has(child.id)) linksByChild.set(child.id, []);
      linksByChild.get(child.id).push(link);
    }
  }
  function branch(node, depth) {
    const s = node.session, overview = s.overview || {}, item = element('li', 'tree-branch');
    const details = element('details', `tree-node ${s.id === selected ? 'selected' : ''}`);
    details.dataset.key = `agent:${s.id}`;
    details.open = expansion.has(details.dataset.key) ? expansion.get(details.dataset.key) : depth === 0 || s.id === selected;
    const heading = element('summary', ''), top = element('div', 'tree-heading');
    const activity = sessionActivity(s, connected);
    top.append(element('strong', '', agentName(s)), element('span', `activity-label activity-${activity.kind}`, activity.label));
    heading.append(top, element('span', 'tree-identity', `${s.session_id || 'Identity pending'}${node.children.length ? ` · ${countLabel(node.children.length, 'direct child source')}` : ''}`));
    const parent = node.parent?.session;
    const links = parent ? linksByChild.get(s.id) || [] : [];
    const evidence = element('div', 'tree-evidence');
    if (s.context?.parent_thread_id) {
      const label = links.length > 1 ? `${links.length} spawn results linked` : links.length ? 'Spawn linked' : 'Spawn evidence unavailable';
      evidence.append(element('span', links.length ? 'spawn-linked' : 'evidence-gap', label));
    }
    for (const {label, warning} of toolEvidence(s.metrics)) evidence.append(element('span', warning ? 'evidence-gap' : '', label));
    heading.append(evidence);
    const task = snapshot.include_content ? spawnInstruction(links) : '';
    const request = task ? ['Spawn instructions', {content: task}] : ['First request', overview.first_request, 'Not available in indexed records'];
    for (const [label, entry, empty] of [request, ['Latest reply', overview.latest_reply, 'No recorded reply available']]) {
      const line = element('div', 'tree-excerpt');
      line.append(element('b', '', label), ' ', document.createTextNode(preview(entry, snapshot.include_content ? empty : 'Content hidden')));
      heading.append(line);
    }
    details.append(heading);
    const body = element('div', 'tree-body');
    if (node.note) body.append(element('p', 'tree-caution', node.note));
    const information = element('details', 'tree-inspect'); information.dataset.key = `inspect:${s.id}`;
    information.open = expansion.get(information.dataset.key) || false;
    information.append(element('summary', '', 'Inspect messages & provenance'));
    information.append(element('p', 'muted', s.context?.parent_thread_id ? `Parent: ${s.context.parent_thread_id} · ${s.parent_evidence || 'recorded relationship'}` : 'No parent recorded for this source.'));
    for (const [label, entry] of [['First recorded user request', overview.first_request], ['Latest recorded assistant reply', overview.latest_reply]]) {
      if (!entry) continue;
      const message = element('details', 'tree-message'); message.dataset.key = `message:${s.id}:${entry.kind}`;
      message.open = expansion.get(message.dataset.key) || false;
      message.append(element('summary', '', label), element('pre', 'tree-content', prettyContent(entry.content)));
      if (entry.clipped) message.append(element('p', 'muted', 'Excerpt limited to 1 KiB. Open the trace for more content.'));
      message.append(provenance(entry)); information.append(message);
    }
    information.append(element('p', 'muted', `Last recorded turn: ${s.metrics?.last_turn || 'unavailable'}. The first request may include inherited context where the source does not identify its boundary; it is not a verified spawn instruction.`));
    if (s.delegations_omitted) body.append(element('p', 'tree-caution', `${s.delegations_omitted} older delegation links omitted from the tree cache. Check History for the original records.`));
    for (const {result} of links) {
      const card = element('details', 'tree-delegation tool');
      card.dataset.key = `spawn:${s.id}:${result.id}`;
      card.append(element('summary', '', result.request ? 'Recorded spawn request & result' : 'Recorded spawn result'));
      appendEvidence(card, result, parent, {spawn: true});
      body.append(card);
    }
    if (parent && !links.length) body.append(element('p', 'tree-caution', 'No unique spawn result links this child to the parent in retained evidence. The first request may include inherited context.'));
    body.append(information);
    if (s.context?.parent_thread_id) appendParentFollowup(body, s, overview.latest_reply);
    const tools = element('button', 'tree-tools', 'View tools');
    tools.addEventListener('click', () => {
      $('event-type').value = 'tool.';
      $('trace-search').value = '';
      currentHistory = null;
      searchSession({query: '', kind: 'tool.'}, s.id);
    });
    body.append(tools);
    const open = element('button', 'tree-open', 'Open trace →');
    open.addEventListener('click', () => { mode = 'history'; navigateAgent(s.id); }); body.append(open); details.append(body); item.append(details);
    if (node.children.length) {
      const children = element('ul', 'tree-children');
      // Cap visual indentation, retaining every relationship in a deep tree.
      if (depth >= 4) children.classList.add('tree-flat-indent');
      for (const child of node.children) children.append(branch(child, depth + 1));
      details.append(children);
    }
    return item;
  }
  for (const root of agentForest(currentTree.sessions)) list.append(branch(root, 0));
  pane.append(list);
}

async function loadFiles() {
  const id = selected;
  const s = session();
  if (!id || !s || mode !== 'files') return;
  filesController?.abort();
  const version = ++filesVersion;
  if (!snapshot.include_content) {
    filesState = {loading: false, error: '', progress: '', noContent: true, result: null, limited: false, sourceID: id};
    renderTimeline(true);
    return;
  }
  filesController = new AbortController();
  filesState = {loading: true, error: '', progress: 'Scanning session for edited files…', noContent: false, result: null, limited: false, sourceID: id};
  renderTimeline(true);
  try {
    const history = await loadWorkHistory(api, s, filesController.signal, count => {
      if (version !== filesVersion || id !== selected) return;
      filesState = {...filesState, progress: `Scanning session… ${count} events read`};
      renderTimeline(true);
    });
    if (version !== filesVersion || id !== selected) return;
    filesState = {
      loading: false,
      error: '',
      progress: '',
      noContent: false,
      result: extractEditedFiles(history.events, s.directory || ''),
      limited: history.limited,
      sourceID: id,
    };
  } catch (error) {
    if (version !== filesVersion || id !== selected || error.name === 'AbortError') return;
    filesState = {
      loading: false,
      error: error instanceof HistoryOwnerError ? error.message : 'Could not scan edited files consistently. Click Refresh to try again.',
      progress: '',
      noContent: false,
      result: null,
      limited: false,
      sourceID: id,
    };
  } finally {
    if (version === filesVersion && id === selected && mode === 'files') renderTimeline(true);
  }
}

async function loadAgentTree() {
  const id = selected; if (!id || mode !== 'agents') return;
  try {
    const result = await api(`/api/agents?id=${encodeURIComponent(id)}`);
    if (selected !== id || mode !== 'agents') return;
    currentTree = result; renderTimeline();
  } catch (error) {
    if (selected !== id || mode !== 'agents') return;
    currentTree = {error: error.message}; renderTimeline();
  }
}
async function loadLive() {
  const id = selected; if (!id) return;
  const result = await api(`/api/session?id=${encodeURIComponent(id)}`);
  if (id !== selected) return;
  notice('', 'live');
  detailedSession = result.session;
  currentLive = result.events; renderHeading(); if (mode === 'live' || mode === 'metrics' || detailedSession.capture_mode === 'snapshot_observation') renderTimeline();
}

function renderDiagnostics() {
  const {problems, unrecognized, problemTotal, unrecognizedTotal} = splitDiagnostics(snapshot.diagnostics);
  $('diagnostic-count').textContent = problemTotal;
  $('diagnostics-button').title = `${problemTotal} problems · ${unrecognizedTotal} unrecognized records (expected as formats change)`;
  if (!$('diagnostics').open) return;
  const body = $('diagnostic-body'); body.replaceChildren();
  for (const root of snapshot.roots) { const row = element('div', 'diagnostic-root'); row.append(element('strong', '', `${root.agent} · ${root.status}`), document.createTextNode(root.path), element('p', '', root.detail || 'Initial source scan in progress.')); if (root.coverage) row.append(element('p','',root.coverage)); body.append(row); }
  const section = (heading, note, rows) => {
    body.append(element('h3', 'diagnostic-heading', heading), element('p', 'muted', note));
    for (const [key, count] of rows) { const row = element('div', 'diagnostic-row'); row.append(element('span', '', key), element('strong', '', count)); body.append(row); }
  };
  section(`Problems · ${problemTotal}`, problemTotal ? 'Invalid or oversized records, unavailable or rewritten sources, and limits. These can hide evidence.' : 'No invalid records, source problems or limits so far.', problems);
  if (unrecognizedTotal) section(`Unrecognized record types · ${unrecognizedTotal}`, 'Record types this adapter version does not interpret. Expected as agent formats change; they are omitted from the conversation view, not errors.', unrecognized);
}

document.querySelector('.sidebar').addEventListener('click', event => { const button = event.target.closest('[data-provider]'); if (!button) return; provider = button.dataset.provider; if (overview) browseSessions(); else renderList(); });
$('session-list').addEventListener('click', event => {
  const row = event.target.closest('[data-session]'); if (!row) return;
  if (row.dataset.conversation) {
    const conversation = inventory.bySource.get(row.dataset.session); if (conversation) selectConversation(conversation);
  } else if (row.dataset.session !== selected) selectSession(row.dataset.session);
});
$('inventory-view').addEventListener('change', () => { listMode = $('inventory-view').value; renderList(); renderHeading(); });
$('search').addEventListener('input', renderList);
function showUpdatedActivity() {
  renderList();
  if (!selected) return;
  const family = inventory.bySource.get(selected);
  mode = !['copilot','rovo'].includes(session()?.agent) && listMode === 'conversations' && (family?.source_count > 1 || family?.main_missing) ? 'agents' : 'live';
  renderTimeline(true);
  if (mode === 'agents') loadAgentTree(); else loadLive().catch(error => notice(error.message, 'live'));
}
$('window').addEventListener('change', () => {
  if ($('window').value === 'updates') showUpdatedActivity(); else renderList();
});
$('recent-summary').addEventListener('click', () => { provider = 'all'; $('search').value = ''; $('window').value = 'updates'; showUpdatedActivity(); });
$('history-tab').addEventListener('click', () => { mode = 'history'; if (!currentHistory) loadHistory(); else renderTimeline(true); });
$('files-tab').addEventListener('click', () => { mode = 'files'; if (filesState.sourceID !== selected || filesState.error) loadFiles(); else renderTimeline(true); });
$('metrics-tab').addEventListener('click', () => { mode = 'metrics'; renderTimeline(true); });
$('agents-tab').addEventListener('click', () => { mode = 'agents'; renderTimeline(true); loadAgentTree(); });
$('copy-resume').addEventListener('click', async () => {
  const btn = $('copy-resume');
  const cmd = btn.dataset.command;
  if (!cmd) return;
  try {
    await navigator.clipboard.writeText(cmd);
    btn.textContent = 'Copied!';
    btn.classList.add('copied');
    setTimeout(() => { btn.textContent = 'Copy resume'; btn.classList.remove('copied'); }, 1500);
  } catch {
    notice(`Resume command: ${cmd}`);
  }
});
$('event-type').addEventListener('change', () => renderTimeline(true));
$('trace-search').addEventListener('input', () => renderTimeline(true));
$('live-tab').addEventListener('click', () => { mode = 'live'; renderTimeline(true); loadLive().catch(error => notice(error.message, 'live')); });

function evidenceButton(label, source, query) {
  const button = element('button', 'agent-node', label);
  button.onclick = () => searchSession(query, source.id);
  return button;
}
function searchSession(query, id = selected) {
  if (!id) return;
  if (id !== selected) {
    // Evidence links can cross sources hidden by the current inventory filter.
    // Reveal the destination before rendering, which otherwise reselects a row.
    provider='all'; $('window').value='all'; $('search').value='';
    selected=id; detailedSession=null; currentLive=[]; currentTree=null; currentHistory=null; previousPages=[]; forwardPages=[];
  }
  participant = query.participant || '';
  historyQuery = query; mode = 'history';
  if (query.query === undefined) {
    $('event-type').value = 'all';
    $('trace-search').value = '';
  }
  renderList(); loadHistory();
}
$('trace-filters').addEventListener('submit', event => {
  event.preventDefault();
  if (session()?.capture_mode === 'snapshot_observation') { renderTimeline(); return; }
  searchSession({query: $('trace-search').value, kind: $('event-type').value, ...(participant ? {participant} : {})});
});
$('clear-session-search').addEventListener('click', () => searchSession({}));
$('cancel-history').addEventListener('click', () => { historyController?.abort(); });

$('refresh-history').addEventListener('click', () => {
  if (mode === 'files') {
    loadFiles();
    return;
  }
  outline.reset();
  loadHistory();
});
$('diagnostics-button').addEventListener('click', () => { $('diagnostics').showModal(); renderDiagnostics(); });
$('close-diagnostics').addEventListener('click', () => $('diagnostics').close());

async function saveReview(target, reviewed) {
  const response = await fetch('/api/desktop-review', {
    method: 'POST', headers: {Authorization: 'Bearer ' + token, 'Content-Type': 'application/json'},
    body: JSON.stringify({target, reviewed}), cache: 'no-store'
  });
  if (response.status === 409) {
    await refreshInventory();
    throw Object.assign(new Error(), {status:409});
  }
  if (!response.ok) throw new Error();
  await refreshInventory();
}

// An inventory read already in flight before a review must not restore
// the old decision when it finishes after the post-write refresh.
let inventoryVersion = 0;
async function refreshInventory() {
  const version = ++inventoryVersion;
  try {
    const next = await api('/api/sessions');
    if (version !== inventoryVersion) return;
    const firstConnection = !everConnected;
    snapshot = next; inventory = groupConversations(snapshot.sessions); connected = true; everConnected = true;
    verification.refresh();
    $('connection').textContent = 'Connected · local observer'; $('connection').className = 'connected';
    notice('', 'connection');
    notice(snapshot.include_content ? '' : reveal.available ? 'Metadata only. Choose Reveal session content to inspect one available source privately.' : 'Metadata-only view. Start AgentView with --include-content to read messages and tool payloads.', 'metadata');
    if (firstConnection && !explicitTarget && snapshot.multi_provider) setOverview(true);
    if (firstConnection && menuLink) openMenuFailure();
    else if (sessionLink) {
      if (firstConnection) $('window').value = 'all';
      openSessionLink(sessionLink);
    }
    workspace.restore(explicitTarget);
    renderList(); renderHeading(); renderDiagnostics();
    if (!explicitTarget) tour.maybeStart();
  } catch (error) {
    if (version === inventoryVersion) throw error;
  }
}

async function poll() {
  try {
    await refreshInventory();
    if (overview) return;
    await loadLive(); if (mode === 'metrics') renderTimeline(); if (mode === 'agents') await loadAgentTree();
  } catch (error) {
    connected = false;
    verification.refresh();
    $('connection').textContent = everConnected ? 'Disconnected · retrying' : 'Not connected'; $('connection').className = 'error';
    renderList(); renderHeading();
    if (mode === 'agents') renderTimeline();
    notice(error.message || 'Cannot reach the local observer. Keep agentview serve running.', 'connection');
  } finally {
    setTimeout(poll, 1000);
    trail.refresh();
    failureTree.refresh();
  }
}
poll();

$('export-investigation').addEventListener('click', async () => {
  if (!selected) return;
  const button=$('export-investigation');button.disabled=true;
  try {
    const response=await fetch(`/api/export?id=${encodeURIComponent(selected)}`,{headers:{Authorization:`Bearer ${token}`},cache:'no-store'});
    if(!response.ok)throw new Error(await response.text());
    const blob=await response.blob(), url=URL.createObjectURL(blob),link=element('a');
    link.href=url;link.download='agentview-evidence.jsonl';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000);
    notice('Export contains structural evidence only. Prompts, payloads and paths are removed; identifiers are aliased. Check the coverage footer for completeness.');
  }catch(error){notice(error.message);}finally{button.disabled=false;}
});
