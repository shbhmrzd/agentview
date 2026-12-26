import {providerIcon, providerName} from './helpers.mjs';
import {shortID} from './conversations.mjs';
import {attentionRows, triageRows, attentionReason, createReviews, inboxReview} from './attention-model.mjs';

const $ = id => document.getElementById(id);
const pageSize = 30;
const dates = new Intl.DateTimeFormat(undefined, {dateStyle:'medium', timeStyle:'medium'});

export function failureTime(value) {
  const at = Date.parse(value);
  return Number.isFinite(at) ? dates.format(at) : 'Time unknown';
}

export function failureLabel(metrics) {
  const kind = {'tool.result':'Tool failure', 'hook.summary':'Hook failure', 'api.error':'API error'}[metrics.last_failure_kind] || 'Failure';
  return kind + ' · ' + failureTime(metrics.last_failure_at);
}

function sourceStatus(source) {
  if (source.status === 'unavailable') return 'Source unavailable';
  if (source.status === 'degraded') return 'Last saved snapshot unreadable';
  if (source.status === 'indexing') return 'Indexing';
  if (source.capture_mode === 'snapshot_observation') return 'Saved window only';
  if (source.metrics.partial) return 'Partial coverage';
  return '';
}

// Keep the workspace selection intact until a reviewer explicitly opens a source.
// The queue reads inventory summaries only, even in content mode.
export function createAttention({element, agentName, onView, supportsVerification, onVerify, saveReview}) {
  const dialog = $('attention-dialog'), list = $('attention-list');
  const trigger = $('attention-open'), more = $('attention-more');
  const reviews = createReviews();
  const pending = $('attention-pending'), reviewed = $('attention-reviewed');
  let rows = [], allRows = [], globalMode = false, showingReviewed = false, scope = '';
  let globalPendingCount = 0, latestInventory, latestSessions = [];
  const triage = {kind:'all', repeated:false, order:'recent'};
  const filters = element('div', 'attention-filters');
  function selectFilter(id, label, options, change) {
    const field = element('label');
    field.append(element('span', '', label));
    const select = element('select');
    select.id = id;
    for (const [value, text] of options) {
      const option = element('option', '', text); option.value = value; select.append(option);
    }
    select.onchange = () => { change(select.value); limit = pageSize; refresh(); list.scrollTop = 0; };
    field.append(select); filters.append(field);
  }
  selectFilter('attention-kind', 'Latest failure kind', [['all','All kinds'], ['tool.result','Tool failure'],
    ['hook.summary','Hook failure'], ['api.error','API error'], ['other','Other / unknown']], value => triage.kind = value);
  selectFilter('attention-frequency', 'Recorded failures', [['all','Any count'], ['repeated','2+ records']], value => triage.repeated = value === 'repeated');
  selectFilter('attention-order', 'Prioritize', [['recent','Most recent failure'], ['records','Most failure records']], value => triage.order = value);
  $('attention-scope').after(filters);
  let groups = [], connected = false, limit = pageSize, signature = '';

  let desktop, saving = '', error = '', failedTarget = '';

  // Never mark a shared finding locally. The inbox may reject a stale
  // target, and an interrupted write must not look like a successful review.
  async function changeReview(target, reviewed) {
    if (!connected || saving || inboxReview(desktop, target) !== !reviewed) return;
    saving = target;
    error = failedTarget = '';
    refresh();
    try {
      await saveReview(target, reviewed);
    } catch (e) {
      failedTarget = target;
      error = e.status === 409 ? 'The finding changed. Check the latest failure.' :
        'Could not confirm the review. Check the Mac inbox and try again.';
    } finally {
      saving = '';
      refresh();
    }
  }

  // Bind to the frozen search summary, never to the most recent poll's
  // replacement failure or an arbitrary result on the current page.
  function updateControl(control) {
    if (!control) return;
    const target = control.dataset.target;
    const reviewed = inboxReview(desktop, target);
    const message = failedTarget === target ? error : '';
    control.hidden = reviewed === undefined && !message;
    const [label, button, warning] = control.children;
    label.textContent = 'Mac inbox · Latest failure' + (reviewed ? ' reviewed' : '');
    button.textContent = saving === target ? 'Saving…' : reviewed ? 'Reopen' : 'Mark reviewed';
    button.disabled = !connected || !!saving || reviewed === undefined;
    button.onclick = () => changeReview(target, !reviewed);
    warning.textContent = message;
    warning.hidden = !message;
  }

  function render() {
    if (!dialog.open) return;
    const total = groups.reduce((n, group) => n + group.sources.length, 0);
    const visible = [];
    let remaining = limit;
    for (const {conversation, sources} of groups) {
      if (!remaining) break;
      const batch = sources.slice(0, remaining);
      visible.push({conversation, sources:batch});
      remaining -= batch.length;
    }

    // Update only when displayed evidence changes. Keep keyboard focus and
    // scroll position as the observer refreshes the inventory every second.
    const key = JSON.stringify([connected, globalMode, triage, showingReviewed, total, saving, !!desktop, visible.map(({conversation:c, sources}) =>
      [c.id, c.title, c.project, sources.map(s => [s.id, s.session_id, s.reader_id, s.generation, s.snapshot_revision, agentName(s), s.status,
        s.capture_mode, s.metrics.partial, s.metrics.failure_evidence, s.metrics.last_failure_kind, s.metrics.last_failure_at,
        s.menu_target, inboxReview(desktop, s.menu_target)])])]);
    if (key === signature) return;
    signature = key;
    const focused = document.activeElement.dataset.attentionId;
    const focusedAction = document.activeElement.className;
    const scroll = list.scrollTop;
    let restore;
    list.replaceChildren();
    if (!connected || !total) {
      list.append(element('p', 'attention-empty', !connected ? 'Observer disconnected. Waiting for an update…' :
        showingReviewed ? 'No reviewed sources in this list.' :
        'No recorded failures match this queue. Adjust the triage filters or check All history for coverage gaps.'));
    }
    if (connected) for (const {conversation, sources} of visible) {
      const group = element('section', 'attention-group');
      const header = element('h3');
      const icon = element('span', 'provider-icon ' + conversation.agent, providerIcon(conversation.agent));
      icon.setAttribute('aria-hidden', 'true');
      const project = conversation.project || 'Project unknown';
      const heading = element('span', 'attention-project', project);
      heading.title = project;
      header.append(icon, element('span', 'attention-provider', providerName(conversation.agent)), heading,
        element('span', 'attention-id', shortID(conversation.conversation_id)));
      group.append(header);
      if (conversation.title_from_request) group.append(element('p', 'attention-title', conversation.title));
      for (const source of sources) {
        const row = element('div', 'attention-source');
        const description = element('div', 'attention-description');
        const count = source.metrics.failure_evidence;
        const context = source.context;
        const unnamedChild = context?.parent_thread_id && !context.agent_path && !context.name && !context.agent_id;
        const role = source.agent === 'copilot' ? 'Copilot session' :
          unnamedChild ? context.subagent_kind || 'Child agent' : agentName(source);
        const label = role + ' · ' + shortID(source.session_id || source.id);
        const name = element('strong', '', label);
        name.title = label + ' · Source ' + source.id;
        const status = sourceStatus(source);
        description.append(name, element('span', 'attention-last', (count > 1 ? count + ' records · Last in source order · ' : '') + failureLabel(source.metrics)));
        description.append(element('span', 'attention-reason', attentionReason(source)));
        description.append(element('span', 'attention-next', ['unavailable', 'degraded'].includes(source.status)
          ? 'Next: restore source access, then inspect the recorded evidence.'
          : 'Next: inspect failures' + (supportsVerification(source) && source.status === 'watching' ? ', then check verification.' : ' and confirm the outcome.')));
        if (status) description.append(element('span', 'attention-coverage', status));
        const view = element('button', 'attention-view', 'View failures');
        view.dataset.attentionId = source.id;
        view.disabled = ['unavailable', 'degraded'].includes(source.status);
        view.onclick = () => {
          dialog.close();
          onView(source, {global:globalMode});
        };
        const actions = element('div', 'attention-actions');
        const shared = inboxReview(desktop, source.menu_target) !== undefined;
        if (desktop) description.append(element('span', shared ? 'inbox-scope' : 'attention-coverage',
          shared ? 'Mac inbox · Latest failure' : 'This tab only'));
        const mark = element('button', 'attention-mark', showingReviewed ? (shared ? 'Reopen' : 'Undo review') : 'Mark reviewed');
        if (shared && saving) {
          mark.disabled = true;
          if (source.menu_target === saving) mark.textContent = 'Saving…';
        }
        mark.dataset.attentionId = source.id;
        mark.onclick = () => {
          if (shared) return changeReview(source.menu_target, !showingReviewed);
          if (showingReviewed) reviews.undo(source);
          else reviews.mark(source);
          refresh();
        };
        actions.append(view);
        if (supportsVerification(source)) {
          const verify = element('button', 'attention-verify', 'Verification');
          verify.dataset.attentionId = source.id;
          verify.setAttribute('aria-haspopup','dialog');
          verify.setAttribute('aria-label', 'Verification for ' + label + ' · Source ' + shortID(source.id));
          verify.disabled = source.status !== 'watching';
          verify.onclick = () => onVerify(source.id);
          actions.append(verify);
        }
        actions.append(mark);
        if (focused === source.id) restore = [...actions.children].find(button => button.className === focusedAction);
        row.append(description, actions);
        group.append(row);
      }
      list.append(group);
    }
    more.hidden = !connected || total <= limit;
    $('attention-status').textContent = connected
      ? Math.min(limit, total) + ' of ' + total + ' affected sources · ' + (triage.order === 'records' ? 'Most recorded failures first' : 'Ordered by last recorded failure time')
      : 'Waiting for the local observer';
    list.scrollTop = scroll;
    if (focused) {
      const fallback = connected && !total ? (showingReviewed ? pending : reviewed) : list;
      (restore && !restore.disabled ? restore : fallback).focus({preventScroll:true});
    }
  }

  function refresh() {
    updateControl($('failure-review'));
    $('attention-policy').textContent = desktop ? 'Mac inbox reviews persist. Other reviews clear on reload.' :
      'New failures reopen a review. Reloading clears reviews.';
    $('attention-error').textContent = error;
    $('attention-error').hidden = !error;
    const scoped = reviews.split(rows, desktop);
    const count = scoped.pending.length;
    globalPendingCount = connected ? reviews.pendingCount(latestSessions, desktop) : 0;
    $('attention-count').textContent = connected ? count : '—';
    trigger.disabled = !connected;
    trigger.classList.toggle('has-failures', count > 0);
    if (!dialog.open) return;
    const queues = globalMode && allRows !== rows ? reviews.split(allRows, desktop) : scoped;
    groups = triageRows(showingReviewed ? queues.reviewed : queues.pending, triage);
    pending.setAttribute('aria-pressed', String(!showingReviewed));
    reviewed.setAttribute('aria-pressed', String(showingReviewed));
    pending.textContent = 'To review · ' + queues.pending.length;
    reviewed.textContent = 'Reviewed · ' + queues.reviewed.length;
    $('attention-scope').textContent = (globalMode ? 'All inventory · All providers · All history · Session filters do not apply' : scope) + ' · Queue counts are conversations. Failures can predate the activity window. Kind uses the latest record only.';
    render();
  }

  function switchView(done) {
    showingReviewed = done;
    limit = pageSize;
    refresh();
    list.scrollTop = 0;
  }
  pending.onclick = () => switchView(false);
  reviewed.onclick = () => switchView(true);
  trigger.title = 'Conversations with failures to review in the filtered list';
  function open(global) {
    globalMode = global;
    if (global && connected && latestInventory) allRows = attentionRows(latestInventory, latestInventory.conversations, true);
    limit = pageSize;
    signature = '';
    if (!dialog.open) dialog.showModal();
    switchView(false);
  }
  trigger.onclick = () => open(false);
  $('attention-close').onclick = () => dialog.close();
  more.onclick = () => {
    const previous = list.querySelectorAll('.attention-source').length;
    limit += pageSize;
    render();
    const next = [...list.querySelectorAll('.attention-view')].slice(previous).find(button => !button.disabled);
    (next || list).focus();
  };

  return {
    openAll() { open(true); },
    get pendingCount() { return globalPendingCount; },
    addControl(parent, target) {
      if (!desktop || !target) return;
      const control = element('div', 'inbox-review');
      control.id = 'failure-review';
      control.dataset.target = target;
      const warning = element('span', 'failure-changed');
      warning.setAttribute('role', 'alert');
      control.append(element('span', 'inbox-scope'), element('button'), warning);
      updateControl(control);
      parent.append(control);
    },
    update(inventory, visible, grouped, online, filterScope, sessions, desktopReviews) {
      connected = online;
      scope = filterScope;
      desktop = desktopReviews;
      if (online) reviews.refresh(sessions, desktop);
      rows = online ? attentionRows(inventory, visible, grouped) : [];
      latestInventory = inventory;
      latestSessions = sessions;
      // Full-inventory sorting is only needed while its queue is open.
      allRows = online && globalMode && dialog.open ? (grouped && visible.length === inventory.conversations.length ? rows :
        attentionRows(inventory, inventory.conversations, true)) : [];
      refresh();
    }
  };
}
