import {shortID} from './conversations.mjs';
import {activeWork} from './active-work-model.mjs';
import {providerName, providerIcon} from './helpers.mjs';

const PAGE = 24, MAX = 192, SOURCES = 40;
const dateFormat = new Intl.DateTimeFormat(undefined, {dateStyle:'medium', timeStyle:'short'});
const parsed = value => typeof value === 'number' ? value : Date.parse(value);
const time = value => parsed(value) > 0 ? dateFormat.format(parsed(value)) : 'Time unknown';
const count = (n, noun) => `${n.toLocaleString()} ${noun}${n === 1 ? '' : 's'}`;
function el(tag, cls, text, attrs = {}) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text !== undefined) node.textContent = text;
  for (const [key,value] of Object.entries(attrs)) node.setAttribute(key,String(value));
  return node;
}
function button(text, action, key, cls = '') {
  return el('button', cls, text, {type:'button', 'data-action':action, 'data-key':key});
}
function stamp(label, value) {
  const node = el('span', 'aw-time');
  node.append(document.createTextNode(`${label} `));
  node.append(el('time', '', time(value), parsed(value) > 0 ? {datetime:new Date(parsed(value)).toISOString()} : {}));
  return node;
}
// Patch existing nodes instead of replacing cards: keyboard focus, expanded
// families and the scroll position survive inventory polling.
function patch(node, fresh) {
  if (node.nodeType === 3) { if (node.data !== fresh.data) node.data = fresh.data; return; }
  for (const attr of [...node.attributes]) if (attr.name !== 'open' && !fresh.hasAttribute(attr.name)) node.removeAttribute(attr.name);
  for (const attr of fresh.attributes) if (node.getAttribute(attr.name) !== attr.value) node.setAttribute(attr.name,attr.value);
  const old = [...node.childNodes], used = new Set();
  const keyed = new Map(old.filter(n => n.nodeType === 1 && n.dataset.key).map(n => [n.dataset.key,n]));
  [...fresh.childNodes].forEach((child,index) => {
    const key = child.nodeType === 1 && child.dataset.key;
    let match = key ? keyed.get(key) : old[index];
    if (used.has(match) || (match?.nodeType === 1 && match.dataset.key && !key) || match?.nodeType !== child.nodeType || match?.nodeName !== child.nodeName) match = null;
    if (match) { used.add(match); patch(match,child); } else match = child;
    if (node.childNodes[index] !== match) node.insertBefore(match,node.childNodes[index] || null);
  });
  for (const child of old) if (!used.has(child) && child.parentNode === node) child.remove();
}

export function createActiveWork({root, onOpen, onBrowse, onAttention, onFailures}) {
  root.classList.add('active-work');
  root.setAttribute('aria-label','Active work');
  let inventory, connected = false, pendingCount = 0, limit = PAGE, signature = '';
  const projectKeys = new Map();
  function projectKey(id) { if (!projectKeys.has(id)) projectKeys.set(id, `p${projectKeys.size}`); return projectKeys.get(id); }
  let sources = new Map();
  const sourceLimits = new Map();
  root.addEventListener('click', event => {
    const target = event.target.closest('button[data-action]');
    if (!target || !root.contains(target)) return;
    switch (target.dataset.action) {
      case 'open': { const source = sources.get(target.dataset.source); if (source) onOpen(source); break; }
      case 'failures': { const source = sources.get(target.dataset.source); if (source) onFailures(source); break; }
      case 'browse': onBrowse(); break;
      case 'attention': onAttention(); break;
      case 'more': limit = Math.min(MAX,limit + PAGE); signature = ''; render(); break;
      case 'sources': sourceLimits.set(target.dataset.family, (sourceLimits.get(target.dataset.family) || SOURCES) + SOURCES); signature = ''; render(); break;
    }
  });
  function openButton(source, label, cls, key) {
    const node = button(label,'open',key,cls);
    node.dataset.source = source.id;
    return node;
  }
  function family(row) {
    const c = row.conversation, main = c.main || c.primary || row.sources[0]?.source;
    const card = el('article','aw-card',undefined,{'data-key':`family:${c.id}`});
    const head = el('div','aw-card-head');
    const provider = el('span',`aw-provider aw-provider-${c.agent}`,providerIcon(c.agent),{'aria-label':providerName(c.agent)});
    const title = el('div','aw-card-title');
    title.append(el('span','aw-eyebrow',providerName(c.agent)));
    if (main) title.append(openButton(main,c.title || 'Untitled conversation','aw-title',`title:${c.id}`));
    const active = row.sources.filter(s => s.active).length;
    const status = el('span',`aw-status${active ? ' aw-status-active' : ''}`,active ? `${active} with new activity` : row.sources.find(s => s.kind === 'snapshot')?.label || row.sources[0]?.label || 'No recent updates');
    head.append(provider,title,status);
    card.append(head);
    const evidence = el('div','aw-evidence');
    const newest = row.sources.filter(s => s.active).sort((a,b) => (Date.parse(b.source.last_update_at)||0) - (Date.parse(a.source.last_update_at)||0))[0];
    evidence.append(newest ? stamp('Event observed',newest.source.last_update_at) : stamp('Last recorded activity',row.latest || c.last_activity));
    const focus = newest?.source || main;
    if (focus && focus !== main) {
      const label = focus.context?.name || focus.context?.agent_path || shortID(focus.session_id || focus.id);
      evidence.append(openButton(focus, 'Latest activity · ' + label, 'aw-latest', 'latest:' + focus.id));
    }
    if (connected && focus?.metrics?.failure_evidence && focus.status === 'watching') {
      const review = button('View ' + count(focus.metrics.failure_evidence, 'recorded failure'), 'failures', 'failure:' + focus.id, 'aw-failures');
      review.dataset.source = focus.id;
      evidence.append(review);
    }
    if (c.main_missing) evidence.append(el('span','aw-coverage','Main source unavailable'));
    card.append(evidence);
    const details = el('details','aw-family',undefined,{'data-key':`details:${c.id}`});
    const summary = el('summary','');
    summary.append(el('span','aw-chevron','›',{'aria-hidden':'true'}),el('span','',`${c.child_count ? 'Agent family' : 'Source details'} · ${count(row.sources.length,'source')}`),el('span','aw-family-hint','Inspect sources'));
    details.append(summary);
    const tree = el('ul','aw-sources',undefined,{'aria-label':'Agent family sources'});
    const byNative = new Map(row.sources.filter(s => s.source.session_id).map(s => [s.source.session_id,s.source]));
    const cap = Math.min(sourceLimits.get(c.id) || SOURCES,MAX);
    for (const item of [...row.sources].sort((a,b) => Number(b.active)-Number(a.active) || Number(b.kind === 'snapshot')-Number(a.kind === 'snapshot')).slice(0,cap)) {
      const s = item.source, ctx = s.context || {};
      const li = el('li','aw-source',undefined,{'data-key':`source:${s.id}`});
      let depth = 0, current = s; const seen = new Set([s.id]);
      while (depth < 4) { const parent = byNative.get(current.context?.parent_thread_id); if (!parent || seen.has(parent.id)) break; depth++; seen.add(parent.id); current = parent; }
      li.style.setProperty('--aw-depth',depth);
      const info = el('div','aw-source-info');
      const name = ctx.agent_path || ctx.name || ctx.subagent_kind || (ctx.parent_thread_id ? 'Child agent' : 'Main source');
      info.append(openButton(s,name,'aw-source-name',`open:${s.id}`));
      const native = ctx.agent_id || s.session_id;
      if (native) info.append(el('span','aw-native',native));
      if (ctx.parent_thread_id && !byNative.has(ctx.parent_thread_id)) info.append(el('span','aw-coverage','Parent not in inventory'));
      const meta = el('div','aw-source-meta');
      meta.append(el('span',`aw-source-state${item.active ? ' aw-is-active' : ''}`,item.label));
      const timestamp = item.kind === 'new' ? s.last_update_at : item.kind === 'snapshot' ? s.snapshot_updated_at : s.last_activity;
      meta.append(stamp(item.kind === 'new' ? 'Observed' : item.kind === 'snapshot' ? 'Snapshot' : 'Recorded',timestamp));
      const failures = s.metrics?.failure_evidence || 0;
      if (failures) meta.append(el('span','aw-source-failure',`${count(failures,'failure record')} · ${time(s.metrics.last_failure_at)}`));
      li.append(info,meta); tree.append(li);
    }
    details.append(tree);
    if (row.sources.length > cap) {
      const more = button(cap >= MAX ? 'Browse all sources' : `Show more sources (${row.sources.length - cap} remaining)`,cap >= MAX ? 'browse' : 'sources',`sources-more:${c.id}`,'aw-more-sources');
      more.dataset.family = c.id; details.append(more);
    }
    card.append(details);
    return card;
  }
  function render() {
    if (!inventory) return;
    const model = activeWork(inventory,connected);
    const all = inventory.conversations.flatMap(c => c.members);
    sources = new Map(all.map(s => [s.id,s]));
    const failures = [...sources.values()].filter(s => s.metrics?.failure_evidence > 0).length;
    let signatureRemaining = limit;
    const visibleSignature = model.projects.flatMap(project => {
      const eligible = project.conversations.filter(row => !(model.activeCount > 0 || model.snapshotCount > 0) || row.sources.some(s => s.active || s.kind === 'snapshot'));
      const rows = eligible.slice(0,signatureRemaining);
      signatureRemaining -= rows.length;
      if (!rows.length) return [];
      return [[project.id,project.label,eligible.length,rows.map(row => [row.conversation.id,row.conversation.title,row.conversation.main_missing,row.latest,row.sources.length,
        [...row.sources].sort((a,b) => Number(b.active)-Number(a.active) || Number(b.kind === 'snapshot')-Number(a.kind === 'snapshot'))
          .slice(0,Math.min(sourceLimits.get(row.conversation.id) || SOURCES,MAX)).map(item => {
            const s = item.source;
            return [s.id,s.agent,s.session_id,s.context,s.last_activity,s.last_update_at,s.snapshot_updated_at,s.metrics?.failure_evidence,s.metrics?.last_failure_at,item.active,item.kind,item.label];
          })])]];
    });
    const nextSignature = JSON.stringify([connected,pendingCount,limit,model.activeCount,model.snapshotCount,model.conversationCount,failures,visibleSignature,[...sourceLimits]]);
    if (signature === nextSignature) return;
    signature = nextSignature;
    const fresh = el('section','active-work');
    const heading = el('header','aw-heading');
    const title = el('div',''); title.append(el('p','aw-eyebrow','Your workspace'),el('h1','','Active work'),el('p','aw-intro','Select a conversation or expand its sources to follow delegated work.'));
    const browse = button('Browse all sessions →','browse','browse','aw-browse'); heading.append(title,browse); fresh.append(heading);
    const overview = el('div','aw-overview');
    const signals = el('div','aw-signals');
    signals.append(el('span',`aw-observer${connected ? ' aw-connected' : ''}`,connected ? 'Observer connected' : 'Observer disconnected'));
    const stats = el('div','aw-stats');
    for (const [n,label] of [[model.activeCount,'sources with new activity'],[model.snapshotCount,'changed snapshots'],[model.conversationCount,'conversations']]) {
      const stat = el('div','aw-stat'); stat.append(el('strong','',Number(n || 0).toLocaleString()),el('span','',label)); stats.append(stat);
    }
    signals.append(stats,el('p','aw-observation-note','Activity reflects transcript updates in the last 2 minutes. Agent processes may still be working or waiting.'));
    const attention = button('','attention','attention','aw-attention');
    if (!connected) attention.setAttribute('disabled','');
    attention.append(el('span','aw-attention-top','Needs attention'),el('strong','',String(pendingCount)),el('span','',`${count(pendingCount,'unreviewed source')} · all history`),el('span','aw-attention-total',`${count(failures,'source')} with recorded failures`),el('span','aw-attention-link',connected ? 'Review failures →' : 'Reconnect to review'));
    overview.append(signals,attention); fresh.append(overview);
    const active = model.activeCount > 0;
    const sectionHead = el('div','aw-section-heading');
    const sectionTitle = el('h2','',active || model.snapshotCount > 0 ? 'Recent changes by project' : 'Recent work by project');
    sectionHead.append(sectionTitle,el('span','',active || model.snapshotCount > 0 ? 'Transcript events & saved snapshots' : 'Latest recorded conversations'));
    fresh.append(sectionHead);
    if (!active) fresh.append(el('p','aw-fallback',connected ? 'No new transcript activity in the last 2 minutes. Showing recent work.' : 'Connection lost. Showing the last inventory; reconnect to observe new activity.'));
    let shown = 0, total = 0;
    const projects = el('div','aw-projects');
    for (const project of model.projects) {
      const rows = project.conversations.filter(row => !(active || model.snapshotCount > 0) || row.sources.some(s => s.active || s.kind === 'snapshot'));
      total += rows.length;
      const visible = rows.slice(0,Math.max(0,limit-shown));
      if (!visible.length) continue;
      shown += visible.length;
      const group = el('section','aw-project',undefined,{'data-key':`project:${projectKey(project.id)}`});
      const head = el('header','aw-project-heading');
      head.append(el('span','aw-project-icon','⌑',{'aria-hidden':'true'}),el('h3','',project.label || 'Unknown project'),el('span','aw-project-count',count(rows.length,'conversation')));
      group.append(head);
      const cards = el('div','aw-cards');
      visible.forEach(row => cards.append(family(row))); group.append(cards); projects.append(group);
    }
    if (!total) {
      const empty = el('div','aw-empty');
      empty.append(el('span','aw-empty-icon','◇',{'aria-hidden':'true'}),el('h3','','Your work will appear here'),el('p','','Imported conversations are grouped by project, with each agent source one click away.'),button('Browse all sessions','browse','empty-browse','aw-browse'));
      projects.append(empty);
    }
    fresh.append(projects);
    if (total > shown) fresh.append(button(limit >= MAX ? `Browse all ${total.toLocaleString()} conversations →` : `Show more conversations (${(total-shown).toLocaleString()} remaining)`,limit >= MAX ? 'browse' : 'more','more','aw-more'));
    const scroll = root.scrollTop;
    // Root owns the externally controlled hidden attribute and accessible name.
    const holder = el('div','aw-content',undefined,{'data-key':'content'});
    holder.append(...fresh.childNodes);
    if (!root.firstChild) root.append(holder); else patch(root.firstChild,holder);
    root.scrollTop = scroll;
  }
  return {update(next, isConnected, pending = 0) { inventory = next; connected = isConnected; pendingCount = pending; render(); }};
}
