import {providerName} from './helpers.mjs';
import {failureTime} from './attention.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';
import {failureRecovery} from './failure-recovery.mjs';
import {failureFollowup} from './failure-followup.mjs';

const $ = id => document.getElementById(id);
const identity = s => s && JSON.stringify([s.id, s.agent, s.session_id, s.path, s.reader_id, s.generation,
  s.capture_mode, s.status, s.context?.parent_thread_id, s.context?.agent_id]);
const time = e => failureTime(e.time_status === 'source' ? e.time : '');
function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

// A retry appears at its result position, or at its request if still pending.
// Links use positions in this read only. Timestamps and call IDs can repeat.
function steps(history, recovery, followup) {
  const failure = history.events[recovery.index];
  const rows = recovery.attempts.map(({request, result, outcome}, i) => ({
    index: result ?? request, request, result, outcome, kind: i ? 'retry' : 'failure',
    title: !i ? 'Selected failure' : 'Matching call · ' +
      (outcome === 'success' ? 'succeeded' : outcome === 'failure' ? 'failed' : 'outcome unknown')
  }));
  if (!rows.length) {
    const title = {'hook.summary':'Hook failure', 'api.error':'API error', 'tool.result':'Tool failure'}[failure.kind];
    rows.push({index: recovery.index, title: title || 'Failure', kind:'failure', outcome:'failure'});
  }
  return [...rows, ...followup.items].sort((a,b) => a.index - b.index);
}

function showRecord(pane, history, index, label, includeContent, provenance) {
  const event = history.events[index];
  const row = el('article');
  const heading = el('h4', label);
  heading.append(el('span', 'Event ' + (index + 1)));
  row.append(heading);
  const outcome = event.outcome;
  const result = outcome?.exit_code != null ? 'Exit ' + outcome.exit_code :
    outcome?.basis === 'native_is_error' && ['success','failure'].includes(outcome.status)
      ? 'is_error=' + (outcome.status === 'failure') : outcome?.status;
  row.append(el('div', [event.tool || event.kind, result, time(event)].filter(Boolean).join(' · '), 'trail-meta'));
  if (includeContent && event.captured) {
    const text = event.content || '(empty)';
    row.append(el('pre', text.slice(0, 32768)));
    if (event.clipped || text.length > 32768) row.append(el('p', 'Preview truncated.'));
  } else if (includeContent) row.append(el('p', 'Content unavailable.'));
  if (event.gap) row.append(el('p', event.gap));
  row.append(provenance(event));
  pane.append(row);
}

function render(body, history, recovery, followup, options) {
  const {includeContent, provenance, openChild} = options;
  const rows = steps(history, recovery, followup);
  const recap = el('section', null, 'trail-recap');
  recap.dataset.status = recovery.status;
  recap.append(el('h3', recovery.title), el('p', recovery.detail));
  if (followup.note) recap.append(el('p', followup.note));
  const rail = el('section', null, 'trail-rail');
  rail.append(el('h3', 'Source order'));
  const list = el('ol'), more = el('button', 'Show more events');
  const evidence = el('section');
  evidence.id = 'trail-evidence';
  evidence.tabIndex = 0;
  evidence.setAttribute('aria-label', 'Selected evidence');
  rail.append(list, more);
  const layout = el('div', null, 'trail-layout');
  layout.append(rail, evidence);
  body.replaceChildren(recap, layout);

  let active, rendered = 0;
  function choose(item, button) {
    active?.setAttribute('aria-pressed', 'false');
    active = button;
    active.setAttribute('aria-pressed', 'true');
    evidence.replaceChildren(el('h3', item.title));
    if (item.detail) evidence.append(el('p', item.detail));
    const show = (index, label) => showRecord(evidence, history, index, label, includeContent, provenance);
    if (item.request != null) {
      show(item.request, 'Request');
      if (item.result != null) show(item.result, 'Result');
      else evidence.append(el('p', 'No paired result in this read.'));
    } else show(item.index, 'Recorded event');
    if (item.childID) {
      const child = el('button', 'Open child history');
      child.onclick = () => openChild(item);
      evidence.append(child);
    }
    evidence.scrollTop = 0;
  }

  function showMore() {
    const end = Math.min(rendered + 30, rows.length);
    for (; rendered < end; rendered++) {
      const step = rows[rendered], event = history.events[step.index];
      const li = el('li'), button = el('button', null, 'trail-step');
      button.dataset.kind = step.kind;
      button.dataset.tone = step.outcome || 'context';
      button.setAttribute('aria-pressed', 'false');
      const code = event.outcome?.exit_code;
      const label = code == null ? step.title : step.title + ' · Exit ' + code;
      button.append(el('strong', label), el('span', 'Event ' + (step.index + 1) + ' · ' + time(event)));
      button.onclick = () => {
        choose(step, button);
        if (matchMedia('(max-width: 680px)').matches) evidence.focus();
      };
      li.append(button);
      list.append(li);
      if (!active) choose(step, button);
    }
    more.hidden = rendered === rows.length;
  }
  more.onclick = () => {
    const first = rendered;
    showMore();
    list.children[first].firstChild.focus();
  };
  showMore();
}

export function createFailureTrail({api, inventory, selected, provenance, navigate, openTree}) {
  const dialog = $('failure-trail'), body = $('trail-body'), reload = $('trail-reload');
  const status = $('trail-status'), update = $('trail-update');
  let anchor, owner, controller;
  const current = () => inventory()?.sessions.find(source => source.id === selected());

  function clear(message = '') {
    controller?.abort();
    controller = owner = null;
    update.hidden = true;
    body.replaceChildren();
    reload.textContent = 'Reload evidence';
    status.textContent = message;
  }
  function refresh() {
    if (!dialog.open || !owner) return;
    const source = current();
    if (identity(source) !== identity(owner) || inventory().include_content !== anchor.includeContent) {
      clear('Source changed or disconnected. Refresh history before investigating.');
      return;
    }
    if (source.last_activity !== owner.last_activity || source.live_count !== owner.live_count ||
        source.last_update_at !== owner.last_update_at || source.menu_target !== owner.menu_target) {
      update.hidden = false;
    }
  }
  async function read() {
    clear();
    const source = current();
    if (!source || source.status !== 'watching' || identity(source) !== anchor.identity ||
        inventory().include_content !== anchor.includeContent) {
      clear('Source unavailable or changed. Refresh history before investigating.');
      return;
    }
    owner = source;
    controller = new AbortController();
    const {signal} = controller;
    reload.textContent = 'Cancel read';
    status.textContent = 'Reading this source…';
    try {
      const read = await loadWorkHistory(api, source, signal, n => {
        status.textContent = n + ' events read…';
      }, {consequences:true});
      refresh();
      if (signal.aborted || !dialog.open) return;
      controller = null;
      reload.textContent = 'Reload evidence';
      const history = {session:source, ...read};
      const options = {includeContent:anchor.includeContent, source, sessions:inventory().sessions};
      const recovery = failureRecovery(history, anchor.ref, options);
      if (recovery.index < 0) {
        clear(read.limited ? 'Read limit reached before this failure could be verified.' :
          'This failure could not be matched. Refresh history to choose a current record.');
        return;
      }
      const followup = failureFollowup(history, recovery.index, options);
      function openChild(item) {
        refresh();
        if (!owner) return;
        // Verify the relationship again. Parent activity can reassign a child,
        // and another source may now claim the same native agent ID.
        const sessions = inventory().sessions;
        const child = options.sessions.find(s => s.id === item.childID);
        const valid = child && update.hidden && identity(child) === identity(sessions.find(s => s.id === item.childID)) &&
          failureFollowup(history, recovery.index, {...options, sessions}).items.some(
            next => next.index === item.index && next.childID === item.childID);
        if (!valid) {
          status.textContent = 'Child link changed. Reload evidence before opening the child.';
          return;
        }
        dialog.close();
        navigate(child.id);
      }
      render(body, history, recovery, followup, {...options, provenance, openChild});
      body.scrollTop = 0;
      status.textContent = [history.events.length + ' events', 'Read at ' + failureTime(history.readAt),
        history.partial ? 'Incomplete history' : '', options.includeContent ? 'Content enabled' :
          'Metadata only · Inputs and messages hidden'].filter(Boolean).join(' · ');
    } catch (error) {
      if (!signal.aborted) clear(error instanceof HistoryOwnerError ? error.message :
        'Could not verify a consistent history. Reload evidence to try again.');
    }
  }
  function addAction(card, event) {
    if (typeof event.failure_ref !== 'string' || !/^[a-f0-9]{32}$/.test(event.failure_ref)) return;
    const ref = event.failure_ref;
    const button = el('button', 'What happened next', 'trail-open');
    button.setAttribute('aria-haspopup', 'dialog');
    button.setAttribute('aria-label', 'What happened next');
    button.setAttribute('aria-controls', 'failure-trail');
    button.onclick = () => {
      const source = current();
      anchor = {ref, identity:identity(source), includeContent:inventory()?.include_content};
      $('trail-source').textContent = source ? [providerName(source.agent), source.project,
        source.context?.parent_thread_id ? 'Worker' : ''].filter(Boolean).join(' · ') : 'Failure investigation';
      dialog.showModal();
      read();
    };
    const tree = el('button', 'Trace across agents', 'trace-across');
    tree.setAttribute('aria-haspopup', 'dialog');
    tree.setAttribute('aria-controls', 'failure-tree');
    tree.onclick = () => openTree({ref});
    card.append(button, tree);
  }
  reload.onclick = () => controller ? clear('Read cancelled.') : read();
  $('trail-close').onclick = () => dialog.close();
  dialog.onclose = () => {
    if (dialog.open) return;
    clear();
    anchor = null;
    $('trail-source').textContent = '';
  };
  return {addAction, refresh};
}
