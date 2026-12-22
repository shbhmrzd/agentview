import {providerName} from './helpers.mjs';
import {inspectTools} from './inspector.mjs';

const key = value => typeof value === 'string' && /^[a-f0-9]{32}$/.test(value);
const labels = new Map([
  ['message.user','You'], ['message.assistant','Assistant'], ['tool.requested','Input payload'],
  ['tool.started','Execution arguments'], ['tool.result','Recorded result']
]);

// Resolve only from the current inventory. The detailed session can be stale.
export function revealTarget(snapshot, selected) {
  if (snapshot?.include_content !== false) return;
  const row = snapshot.sessions.find(s => s.id === selected);
  if (row?.status !== 'watching' || !key(row.id) || !key(row.reveal_ref) ||
      !['codex','claude','rovo'].includes(row.agent) || !row.session_id) return;
  return {id:row.id, ref:row.reveal_ref, agent:row.agent, session_id:row.session_id};
}

export function createReveal({element, notice, read}) {
  const bridge = window.webkit?.messageHandlers?.reveal;
  if (!bridge?.postMessage) return {available:false, refresh(){}, hide(){}};
  const $ = id => document.getElementById(id);
  const trigger = $('reveal-open'), dialog = $('reveal-dialog'), body = $('reveal-events');
  const earlier = $('reveal-earlier'), status = $('reveal-status'), filter = $('reveal-filter');
  let active, previous, busy = false;

  function current() {
    const {inventory,selected} = read();
    return revealTarget(inventory,selected);
  }

  function sameSource(target) {
    return target && active && active.id === target.id && active.ref === target.ref &&
      active.agent === target.agent && active.session_id === target.session_id;
  }

  function hide(send = true) {
    if (!active) return;
    active = previous = undefined;
    busy = false;
    body.replaceChildren();
    status.textContent = $('reveal-source').textContent = '';
    filter.value = '';
    earlier.hidden = true;
    dialog.close();
    if (send) {
      try { Promise.resolve(bridge.postMessage({action:'close'})).catch(() => {}); }
      catch { /* The observer can already be disconnected. */ }
    }
  }

  function refresh() {
    const target = current();
    if (active && !sameSource(target)) hide();
    trigger.hidden = !target;
  }

  function payload(parent, entry) {
    // Never render agent output as HTML or load remote markup.
    parent.append(element('pre','',entry.captured && typeof entry.content === 'string'
      ? entry.content || 'Empty content' : 'Content unavailable'));
    if (entry.clipped) parent.append(element('small','reveal-warning','Excerpt only · content was clipped'));
  }

  function display(page) {
    const rows = page.events.filter(e => labels.has(e.kind));
    const {byEvent} = inspectTools(rows);
    for (const event of rows) {
      const article = element('article',event.kind === 'message.user' ? 'reveal-user' : '');
      article.dataset.kind = event.kind;
      const heading = element('header','');
      heading.append(element('strong','',labels.get(event.kind)));
      if (event.tool) heading.append(element('code','',event.tool));
      if (event.error) heading.append(element('small','reveal-warning','Error'));
      if (event.time_status === 'source' && event.time)
        heading.append(element('time','',new Date(event.time).toLocaleTimeString()));
      article.append(heading);
      if (event.call_id) article.append(element('code','reveal-call',event.call_id));
      if (event.kind === 'tool.result') {
        const request = byEvent.get(event)?.request;
        if (request) {
          const matched = element('details','');
          matched.append(element('summary','','Matched input payload'));
          payload(matched,request);
          article.append(matched);
        } else article.append(element('small','reveal-warning','No confirmed input link in this read.'));
      }
      payload(article,event);
      body.append(article);
    }
    status.textContent = page.coverage || 'Only the events in this read are shown.';
    previous = page.previous;
    earlier.hidden = !previous;
    filter.disabled = false;
    filter.onchange();
  }

  filter.onchange = () => {
    const rows = [...body.querySelectorAll('article')];
    for (const row of rows) row.hidden = !row.dataset.kind.startsWith(filter.value);
    $('reveal-empty').hidden = rows.some(row => !row.hidden);
    body.scrollTop = 0;
  };

  async function load(target, cursor) {
    if (busy || target !== active || !sameSource(current())) return;
    busy = filter.disabled = earlier.hidden = true;
    body.replaceChildren();
    $('reveal-empty').hidden = true;
    status.textContent = cursor ? 'Reading earlier events…' : 'Waiting for approval on this Mac…';
    try {
      const page = await bridge.postMessage(cursor ? {action:'earlier', ...target, previous:cursor} : {action:'open', ...target});
      // A late native reply must never populate a closed or reopened dialog.
      if (active !== target) return;
      if (page?.cancelled || !dialog.open || !sameSource(current())) return hide();
      display(page);
      busy = false;
    } catch {
      if (active !== target) return;
      hide();
      notice('Could not reveal this source. Check its status and try again.', 'reveal');
    }
  }

  trigger.onclick = () => {
    const target = current();
    if (active || !target || document.hidden) return;
    notice('', 'reveal');
    active = target;
    $('reveal-source').textContent = providerName(target.agent) + ' · ' + target.session_id;
    dialog.showModal();
    load(target);
  };
  earlier.onclick = () => { if (active && previous) load(active, previous); };
  $('reveal-hide').onclick = () => hide();
  dialog.oncancel = e => { e.preventDefault(); hide(); };
  dialog.onclose = () => { if (!dialog.open) hide(); };
  window.addEventListener('agentview-hide-reveal', () => hide(false));
  window.addEventListener('pagehide', () => hide());
  document.addEventListener('visibilitychange', () => { if (document.hidden) hide(); });
  return {available:true, refresh, hide};
}
