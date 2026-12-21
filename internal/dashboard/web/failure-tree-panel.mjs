import {literalObject} from './check-evidence.mjs';
import {failureTime} from './attention.mjs';
import {shortID} from './conversations.mjs';
import {providerName} from './helpers.mjs';
import {analyzeFailureTree} from './failure-tree-analysis.mjs';
import {loadFailureTree, treeFingerprint} from './failure-tree-sources.mjs';

function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

function action(text, click, cls) {
  const button = el('button', text, cls);
  button.onclick = click;
  return button;
}

function count(n, singular) {
  return n + ' ' + singular + (n === 1 ? '' : 's');
}

function laneName({history, parent}) {
  const {session_id, context} = history.session;
  return parent == null ? 'Main agent' : context?.agent_path?.split('/').pop() ||
    context?.name || shortID(context?.agent_id || session_id);
}

function label(e) {
  const outcome = e.outcome;
  const status = outcome?.exit_code != null ? 'Exit ' + outcome.exit_code :
    outcome?.basis === 'native_is_error' && ['success','failure'].includes(outcome.status)
      ? 'is_error=' + (outcome.status === 'failure') : outcome?.status;
  return [e.tool || e.kind, status].filter(Boolean).join(' · ');
}

function focusPane(node) {
  node.focus({preventScroll:true});
  node.scrollIntoView({block:'start'});
}

// A record number is local to its lane. Keep payloads out of the tree and
// materialize only the selected record, using the same read as the finding.
function inspect(pane, history, name, index, title, {provenance, openHistory}) {
  const event = history.events[index];
  pane.replaceChildren(el('div', 'Evidence', 'eyebrow'), el('h3', title),
    el('strong', name + ' · Event ' + (index + 1)),
    el('p', label(event)), el('p', failureTime(event.time_status === 'source' ? event.time : '')));
  if (event.captured) {
    const text = event.content || '(empty)';
    const clipped = event.clipped || text.length > 32768;
    const raw = el('pre', text.slice(0, 32768));
    const payload = !clipped && event.kind === 'tool.result' && literalObject(text);
    if (payload && Number.isSafeInteger(payload.exit_code) && payload.exit_code === event.outcome?.exit_code &&
        typeof payload.output === 'string' && payload.output && Object.keys(payload).length === 2) {
      const details = el('details');
      details.append(el('summary', 'Raw result'), raw);
      pane.append(el('pre', payload.output), details);
    } else pane.append(raw);
    if (clipped) pane.append(el('p', 'Preview truncated.'));
  } else pane.append(el('p', 'Content unavailable.'));
  if (event.gap) pane.append(el('p', event.gap));
  pane.append(provenance(event), action('Open agent history', () => openHistory(history.session.id), 'ft-history'));
  pane.scrollTop = 0;
}

function drawPath(path, evidence, lanes, names, finding, options) {
  const {lane, index, recovery, hops, title, detail, tone} = finding;
  const recap = el('div', null, 'ft-recap');
  recap.append(el('h3', title), el('p', detail));
  path.dataset.tone = tone;
  path.replaceChildren(recap);
  path.scrollTop = 0;

  let active;
  function link(row, owner, position, kind, caption) {
    if (position == null) return;
    const button = action(caption + ' · ' + (position + 1), () => {
      select();
      if (matchMedia('(max-width: 920px)').matches) focusPane(evidence);
    }, 'ft-record');
    function select() {
      active?.setAttribute('aria-pressed', 'false');
      active = button;
      active.setAttribute('aria-pressed', 'true');
      inspect(evidence, lanes[owner].history, names[owner], position, caption, options);
    }
    Object.assign(button.dataset, {kind, lane:owner, index:position});
    button.setAttribute('aria-pressed', 'false');
    button.setAttribute('aria-controls', 'ft-evidence');
    row.append(button);
    if (kind === 'failure') select();
    return button;
  }

  const origin = el('section', null, 'ft-origin');
  origin.append(el('h4', names[lane]));
  if (recovery.title !== title || recovery.detail !== detail)
    origin.append(el('strong', recovery.title), el('p', recovery.detail));
  const records = el('div', null, 'ft-links');
  link(records, lane, recovery.attempts[0]?.request, 'request', 'Request');
  link(records, lane, index, 'failure', 'Failure');
  origin.append(records);
  path.append(origin);

  // A long retry sequence should never push the parent out of reach.
  const attempts = recovery.attempts;
  function retry(parent, i) {
    const {request, result, outcome} = attempts[i];
    const row = el('div', null, 'ft-links');
    link(row, lane, request, 'retry-request', 'Retry ' + i);
    link(row, lane, result, 'retry-result', 'Result · ' + outcome);
    parent.append(row);
  }
  if (attempts.length > 2) {
    const earlier = el('details');
    earlier.append(el('summary', 'Earlier matching calls (' + (attempts.length - 2) + ')'));
    const more = action('Show more attempts', () => {
      const first = earlier.children.length - 1;
      page();
      earlier.children[first].firstChild.focus();
    });
    let cursor = 1;
    function page() {
      more.remove();
      const end = Math.min(attempts.length - 1, cursor + 20);
      while (cursor < end) retry(earlier, cursor++);
      if (cursor < attempts.length - 1) earlier.append(more);
    }
    page();
    origin.append(earlier);
  }
  if (attempts.length > 1) retry(origin, attempts.length - 1);
  // Surface the highest conflicting claim beside the failure. A different
  // runner or an unverified return can never supply this shortcut.
  const conflict = hops.findLast(hop => hop.conflict);
  for (const hop of hops) {
    const {child, parent, request, result, answer, completion, claim} = hop;
    const section = el('section', null, 'ft-hop');
    section.dataset.ordered = String(hop.ordered === true);
    const links = el('div', null, 'ft-links');
    section.append(el('h4', names[child] + ' → ' + names[parent]),
      el('strong', hop.title), el('p', hop.detail), links);
    link(links, parent, request, 'launch', 'Delegation');
    if (result !== completion) link(links, parent, result, 'receipt', 'Launch receipt');
    link(links, child, answer, 'answer', 'Child answer');
    link(links, parent, completion, 'completion', 'Child return');
    const target = link(links, parent, claim, 'claim', 'Completion claim');
    if (target && hop === conflict) {
      const event = lanes[parent].history.events[claim];
      if (event.captured && !event.clipped && event.kind === 'message.assistant') {
        const compare = action(null, () => target.click(), 'ft-compare');
        compare.setAttribute('aria-controls', 'ft-evidence');
        compare.append(el('strong', '“' + event.content.trim() + '”'),
          el('span', names[parent] + ' · Event ' + (claim + 1) + ' · Inspect claim'));
        recap.append(compare);
      }
    }
    path.append(section);
  }
}

function render(body, {lanes}, findings, initial, options) {
  const names = lanes.map((lane, i) => (i + 1) + ' · ' + laneName(lane));
  const layout = el('div', null, 'ft-layout');
  const rail = el('section', null, 'ft-rail');
  const path = el('section'), evidence = el('section');
  path.id = 'ft-path';
  evidence.id = 'ft-evidence';
  path.tabIndex = evidence.tabIndex = 0;
  path.setAttribute('aria-label', 'Failure path');
  evidence.setAttribute('aria-label', 'Selected evidence');
  rail.append(el('h3', 'Delegation tree'), el('p', 'Counts include failures in child agents.'));
  layout.append(rail, path, evidence);
  body.append(layout);

  const headings = [], buttons = new Map();
  function choose(finding) {
    for (const [item, button] of buttons) button.setAttribute('aria-pressed', String(item === finding));
    const ancestors = new Set([finding.lane, ...finding.hops.map(hop => hop.parent)]);
    headings.forEach((heading, i) => heading.classList.toggle('ft-active', ancestors.has(i)));
    drawPath(path, evidence, lanes, names, finding, options);
  }

  function branch(i) {
    const node = el('li');
    const heading = el('div', null, 'ft-agent');
    headings[i] = heading;
    node.append(heading);
    const local = findings.filter(item => item.lane === i);
    for (const item of local) {
      const button = action(null, () => {
        choose(item);
        if (matchMedia('(max-width: 920px)').matches) focusPane(path);
      }, 'ft-failure');
      Object.assign(button.dataset, {lane:i, index:item.index, tone:item.tone});
      button.setAttribute('aria-controls', 'ft-path');
      const event = lanes[i].history.events[item.index];
      button.append(el('strong', label(event)), el('span', 'Event ' + (item.index + 1) + ' · ' + item.title));
      buttons.set(item, button);
      node.append(button);
    }
    let total = local.length;
    const list = el('ol');
    lanes.forEach(({parent}, j) => {
      if (parent !== i) return;
      const child = branch(j);
      list.append(child.node);
      total += child.total;
    });
    if (list.childElementCount) node.append(list);
    heading.append(el('strong', names[i]), el('span', count(total, 'failure')));
    return {node, total};
  }
  const tree = el('ol');
  tree.append(branch(0).node);
  rail.append(tree);
  choose(initial);
  // Scroll only the rail. Keep the dialog header and coverage gaps in view.
  const bottom = buttons.get(initial).getBoundingClientRect().bottom;
  rail.scrollTop = Math.max(0, bottom - rail.getBoundingClientRect().bottom + 10);
}

const identity = s => s && JSON.stringify([s.id, s.agent, s.session_id, s.path, s.reader_id,
  s.generation, s.context?.parent_thread_id, s.context?.agent_id]);

export function createFailureTree({api, inventory, selected, provenance, navigate}) {
  const dialog = document.getElementById('failure-tree');
  const heading = el('h2', 'Failure tree');
  heading.id = 'failure-tree-heading';
  const head = el('header'), title = el('div'), sourceLabel = el('div', null, 'eyebrow');
  title.append(sourceLabel, heading);
  const close = action('✕', () => dialog.close());
  close.id = 'ft-close';
  close.autofocus = true;
  close.setAttribute('aria-label', 'Close failure tree');
  const reload = action('Reload evidence', () => controller ? clear('Read cancelled.') : read());
  reload.id = 'ft-reload';
  head.append(title, reload, close);
  const body = el('div', null, 'ft-body'), status = el('div');
  status.id = 'ft-status';
  status.setAttribute('role', 'status');
  dialog.append(head, status, body);

  let anchor, fingerprint, controller;
  const current = () => inventory()?.sessions.find(s => s.id === selected());
  function clear(message = '') {
    controller?.abort();
    controller = fingerprint = null;
    body.replaceChildren();
    body.scrollTop = 0;
    status.textContent = message;
    reload.textContent = 'Reload evidence';
  }

  function refresh() {
    if (!dialog.open || !anchor) return;
    const source = current();
    if (!source || identity(source) !== anchor.identity || inventory().include_content !== anchor.includeContent) {
      clear('Source changed or disconnected. Reopen the tree from a current source.');
      sourceLabel.textContent = '';
      reload.hidden = true;
    } else if (fingerprint != null && fingerprint !== treeFingerprint(source, inventory().sessions)) {
      clear('Agent activity or links changed. Reload evidence to check the current tree.');
    }
  }

  async function read() {
    clear();
    refresh();
    if (reload.hidden || anchor?.includeContent !== true) return;
    const source = current(), {sessions} = inventory();
    fingerprint = treeFingerprint(source, sessions);
    controller = new AbortController();
    const {signal} = controller;
    status.textContent = 'Resolving the delegation tree…';
    reload.textContent = 'Cancel read';
    const onProgress = n => {
      if (!signal.aborted) status.textContent = 'Reading agent ' + n + '…';
    };
    try {
      const tree = await loadFailureTree({api, source, sessions, signal, onProgress, includeContent:true});
      refresh();
      if (!dialog.open || signal.aborted) return;
      controller = null;
      reload.textContent = 'Reload evidence';
      const {findings, gaps} = analyzeFailureTree(tree, {includeContent:true, ref:anchor.ref});
      if (gaps.length) {
        const coverage = el('details', null, 'ft-gaps');
        coverage.append(el('summary', count(gaps.length, 'coverage gap')),
          ...gaps.map(gap => el('p', gap)));
        coverage.open = findings.length === 0;
        body.append(coverage);
      }
      const {lanes} = tree;
      const focused = anchor.ref != null;
      const initial = focused ? findings.find(({lane,index}) => lane === tree.selected &&
        lanes[lane].history.events[index].failure_ref === anchor.ref) :
        findings.find(item => item.tone === 'danger') || findings[0];
      if (!initial) {
        status.textContent = focused ? 'The selected failure could not be matched. Refresh history and try again.' :
          !lanes.length ? 'No linked histories could be verified.' : gaps.length ?
            'No failures available to inspect. Review the coverage gaps below.' :
            'No recorded failures found across ' + count(lanes.length, 'agent') + '.';
        return;
      }
      function openHistory(id) {
        refresh();
        if (!dialog.open || fingerprint == null) return;
        dialog.close();
        navigate(id);
      }
      status.textContent = [count(lanes.length, 'agent'), count(findings.length, 'failure') + (gaps.length ? ' shown' : ''),
        count(findings.filter(f => f.tone === 'danger').length, 'possible conflict')].join(' · ');
      render(body, tree, findings, initial, {provenance, openHistory});
    } catch {
      if (!signal.aborted) clear('Could not read consistent histories. Reload evidence to try again.');
    }
  }

  function open({ref} = {}) {
    const source = current();
    const includeContent = inventory()?.include_content === true;
    anchor = {identity:identity(source), ref, includeContent};
    sourceLabel.textContent = source ? [providerName(source.agent), source.project].filter(Boolean).join(' · ') : '';
    reload.hidden = !includeContent;
    dialog.showModal();
    if (includeContent) read();
    else clear('Matching child returns and completion claims requires message content. Start a local dashboard with agentview serve --include-content to inspect the failure tree.');
  }
  dialog.onclose = () => {
    if (dialog.open) return;
    clear();
    anchor = null;
    sourceLabel.textContent = '';
  };
  return {open, refresh};
}
