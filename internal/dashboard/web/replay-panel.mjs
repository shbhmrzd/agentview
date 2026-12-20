import {loadTimeline, timelineManifest} from './timeline-sources.mjs';
import {renderTimeline} from './timeline-panel.mjs';
import {replayPrefix, maxSteps} from './coordination-replay.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';
import {relatedSessions, providerName} from './helpers.mjs';

const identity = s => JSON.stringify([s.id,s.agent,s.reader_id,s.session_id,s.generation,s.snapshot_revision]);
function el(tag,text,css) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (css) node.className = css;
  return node;
}
function action(label,fn) {
  const btn = el('button',label);
  btn.onclick = fn;
  return btn;
}

export function createReplay({api,inventory,provenance,navigate}) {
  const dialog = el('dialog');
  dialog.id = 'av-replay';
  dialog.setAttribute('aria-labelledby','replay-title');
  const title = el('h2','Coordination replay');
  title.id = 'replay-title';
  const header = el('div',null,'rp-controls');
  const dismiss = action('Close replay',() => dialog.close());
  header.append(title,dismiss);
  const info = el('p');
  info.setAttribute('role','status');
  const view = el('div');
  dialog.append(header,info,view);
  document.body.append(dialog);
  let controller, owner, scope, initialFamily, timelineActive;

  function reset(note) {
    controller?.abort();
    owner = null;
    timelineActive = false;
    info.textContent = note;
    view.replaceChildren();
  }
  const family = (snapshot,id) => relatedSessions(snapshot.sessions,id);
  const manifest = (snapshot,id) => JSON.stringify([snapshot.include_content,
    family(snapshot,id).map(s => [identity(s),s.status,s.context?.parent_thread_id,
      s.context?.agent_id,s.context?.agent_path,s.context?.forked_from_id])]);
  function refresh() {
    if (!dialog.open || !owner) return;
    const state = inventory();
    if (!state || manifest(state,owner.id) !== scope) {
      reset('The source or its relationships changed. Reopen replay from the agent tree.');
    } else if (timelineActive && timelineManifest(state.sessions,owner) !== initialFamily) {
      reset('Agent activity changed. Reopen replay to compare the latest records.');
    }
  }

  function render(session,sources,history) {
    const {events} = history;
    const max = Math.min(events.length,maxSteps);
    info.textContent = providerName(session.agent) + ' · ' + (session.session_id || 'Unknown ID') +
      ' · Frozen read ' + history.readAt;
    if (!max) { view.append(el('p','No history available for replay.')); return; }
    const single = el('div');
    const switcher = el('div',null,'rp-controls tl-switch');
    const timeline = action('Multi-agent timeline',async () => {
      timelineActive = true;
      refresh();
      if (!owner) return;
      const state = inventory();
      if (state?.include_content !== true) return;
      const {signal} = controller;
      const pending = el('p','Reading related agents…');
      const back = () => {
        timelineActive = false;
        view.replaceChildren(single);
        timeline.focus();
      };
      view.replaceChildren(pending,action('Cancel timeline',() => {
        controller.abort();
        controller = new AbortController();
        back();
      }));
      try {
        const snapshot = await loadTimeline(api,{session,...history},state.sessions,signal,{
          includeContent:true,onProgress:n => { pending.textContent = 'Reading child source ' + n + '…'; }
        });
        if (signal.aborted || !dialog.open) return;
        refresh();
        if (signal.aborted) return;
        renderTimeline(view,snapshot,{includeContent:true,provenance,back});
      } catch {
        if (signal.aborted || !dialog.open) return;
        back();
        info.textContent = 'Could not build a consistent timeline. Reopen replay to try again.';
      }
    });
    timeline.disabled = inventory()?.include_content !== true;
    switcher.append(timeline,el('span',timeline.disabled ? 'Needs --include-content.' :
      'Load linked child histories and follow the recorded handoffs.'));
    view.append(single);
    single.append(switcher);
    single.append(el('p','Step through one transcript in source order. The current inventory supplies child links. A later action cannot establish that an answer was used.'));
    if (history.partial || max !== events.length || sources.length > 100 || session.context?.forked_from_id) {
      single.append(el('p',[
        history.partial && 'Partial history. Some records may be missing.',
        events.length > max && (events.length-max) + ' later loaded events omitted.',
        sources.length > 100 && 'Family exceeds 100 sources. Child links disabled.',
        session.context?.forked_from_id && 'Forked history. Earlier records can be inherited.',
      ].filter(Boolean).join(' '),'rp-warning'));
    }
    const rail = el('div',null,'rp-controls');
    const slider = el('input');
    slider.type = 'range';
    slider.min = 1;
    slider.max = max;
    slider.setAttribute('aria-label','Revealed events');
    const progress = el('p');
    const layout = el('div',null,'rp-layout');
    const log = el('div',null,'rp-list');
    const detail = el('section',null,'rp-detail');
    detail.tabIndex = -1;
    layout.append(log,detail);
    const previous = action('Previous',() => reveal(cursor-1));
    const next = action('Next',() => reveal(cursor+1));
    rail.append(action('Start replay',() => reveal(1)),previous,slider,next,action('Show all',() => reveal(max)));
    single.append(rail,progress,layout);
    let cursor, rows;
    function select(index) {
      const row = rows[index], e = row.event;
      for (const [i,b] of Array.from(log.children).entries()) b.setAttribute('aria-pressed',String(index === i));
      detail.replaceChildren(el('h3',(index+1) + ' · ' + row.title));
      if (row.attempt) detail.append(el('strong','Request ' + row.attempt + ' · ' + (e.tool || 'Unknown tool')));
      if (e.coordination?.target) detail.append(el('p','Requested target · ' + e.coordination.target));
      if (e.communication) detail.append(el('p',(e.communication.author || 'Unknown sender') +
        ' → ' + (e.communication.recipient || 'Unknown recipient')));
      if (row.note) detail.append(el('p',row.note,'rp-warning'));
      if (e.gap) detail.append(el('p',e.gap));
      if (e.outcome) detail.append(el('p','Outcome · ' + e.outcome.status));
      detail.append(el('pre',e.captured ? e.content || '(empty)' : 'Content unavailable'));
      if (e.clipped) detail.append(el('p','Truncated content.'));
      const links = el('div',null,'rp-controls');
      for (const edge of row.links) links.append(action(edge.label + ' · ' + (edge.index+1),() => {
        select(edge.index);
        log.children[edge.index].focus();
      }));
      if (row.child) links.append(action('Open child · ' + row.child.session_id,() => {
        refresh();
        if (!owner) return;
        dialog.close();
        navigate(row.child.id);
      }));
      detail.append(links,provenance(e));
      detail.scrollTop = 0;
    }
    function reveal(position) {
      if (position < 1 || position > max) return;
      cursor = position;
      slider.value = position;
      previous.disabled = cursor === 1;
      next.disabled = cursor === max;
      const result = replayPrefix(session,sources,events,position);
      rows = result.rows;
      progress.textContent = cursor + ' of ' + max + ' revealed · ' + result.matched +
        ' of ' + result.attempts + ' requests paired in these records';
      log.replaceChildren(...rows.map(row => {
        const b = action((row.index+1) + '  ' + row.title,() => {
          select(row.index);
          if (matchMedia('(max-width:760px)').matches) detail.focus();
        });
        if (row.event.tool) b.append(el('small',row.event.tool));
        return b;
      }));
      select(cursor-1);
      log.scrollTop = log.scrollHeight;
    }
    slider.oninput = () => reveal(Number(slider.value));
    reveal(max);
  }

  async function open(session) {
    reset('Reading unfiltered history…');
    dialog.showModal();
    const state = inventory();
    const s = state?.sessions.find(candidate => identity(candidate) === identity(session));
    if (!s || s.status !== 'watching') { reset('Source unavailable. Refresh the tree.'); return; }
    owner = s;
    scope = manifest(state,s.id);
    initialFamily = timelineManifest(state.sessions,s);
    controller = new AbortController();
    const {signal} = controller;
    try {
      const history = await loadWorkHistory(api,s,signal);
      refresh();
      if (dialog.open && !signal.aborted) render(s,family(state,s.id),history);
    } catch (error) {
      if (!signal.aborted) reset(error instanceof HistoryOwnerError ? error.message :
        'This history could not be read reliably. Reopen from the agent tree.');
    }
  }
  dialog.onclose = () => { if (!dialog.open) reset(''); };
  return {refresh,open};
}
