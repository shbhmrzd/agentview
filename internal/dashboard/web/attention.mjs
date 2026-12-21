import {providerIcon, providerName} from './helpers.mjs';
import {shortID} from './conversations.mjs';
import {attentionRows, createReviews, inboxReview} from './attention-model.mjs';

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
  let rows = [], showingReviewed = false, scope = '';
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
    const key = JSON.stringify([connected, showingReviewed, total, saving, !!desktop, visible.map(({conversation:c, sources}) =>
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
        'No recorded failures left to review in this list. Try All history or check source diagnostics for coverage gaps.'));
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
        if (status) description.append(element('span', 'attention-coverage', status));
        const view = element('button', 'attention-view', 'View failures');
        view.dataset.attentionId = source.id;
        view.disabled = ['unavailable', 'degraded'].includes(source.status);
        view.onclick = () => {
          dialog.close();
          onView(source);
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
      ? Math.min(limit, total) + ' of ' + total + ' affected sources · Ordered by last recorded failure time'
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
    const queues = reviews.split(rows, desktop);
    groups = showingReviewed ? queues.reviewed : queues.pending;
    const count = queues.pending.length;
    $('attention-count').textContent = connected ? count : '—';
    trigger.disabled = !connected;
    trigger.classList.toggle('has-failures', count > 0);
    pending.setAttribute('aria-pressed', String(!showingReviewed));
    reviewed.setAttribute('aria-pressed', String(showingReviewed));
    pending.textContent = 'To review · ' + queues.pending.length;
    reviewed.textContent = 'Reviewed · ' + queues.reviewed.length;
    $('attention-scope').textContent = scope + ' · Counts are conversations. Failures can predate the activity window.';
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
  trigger.onclick = () => {
    limit = pageSize;
    signature = '';
    dialog.showModal();
    switchView(false);
  };
  $('attention-close').onclick = () => dialog.close();
  more.onclick = () => {
    const previous = list.querySelectorAll('.attention-source').length;
    limit += pageSize;
    render();
    const next = [...list.querySelectorAll('.attention-view')].slice(previous).find(button => !button.disabled);
    (next || list).focus();
  };

  return {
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
      refresh();
    }
  };
}
