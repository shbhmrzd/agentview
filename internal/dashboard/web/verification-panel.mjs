import {delegationLinks, sameDelegation, delegatedChecks} from './delegated-verification.mjs';
import {loadWorkHistory, HistoryOwnerError} from './work-findings.mjs';
import {providerName, spawnInstruction} from './helpers.mjs';
import {shortID} from './conversations.mjs';
import {verificationReport} from './verification.mjs';
import {completionFinding} from './verification-claims.mjs';
import {addRevisionView} from './revision-panel.mjs';
import {toolRetries} from './tool-retries.mjs';

const $ = id => document.getElementById(id);
const kinds = {claim:'Completion claim', edit:'Edit', retry:'Retry', check:'Check'};
const pageSize = 30;

export function supportsVerification(source) {
  return ['claude','codex'].includes(source?.agent) && source.capture_mode === 'file_observation';
}

const identity = source => JSON.stringify([source.id, source.agent, source.path, source.session_id,
  source.reader_id, source.generation, source.context?.parent_thread_id, source.context?.agent_id]);

function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

// Resolve links against the exact frozen read, even if a newer version of
// the transcript has reused a call ID. Preserve request and result order.
function showEvidence(pane, item, events, provenance) {
  const heading = el('h3', item.title);
  const description = el('p', item.detail);
  pane.replaceChildren(heading);
  if (item.kind === 'claim') {
    const statement = events[item.links.at(-1).index];
    pane.append(el('blockquote', statement.content.trim()));
  }
  pane.append(description);
  appendRecords(pane, item.links, events, provenance, item.kind !== 'claim');
  pane.scrollTop = 0;
}

function appendRecords(pane, links, events, provenance, expand) {
  for (const {index, label} of links) {
    const event = events[index];
    const detail = el('details', null, 'verification-record');
    const summary = el('summary');
    const tag = el('span', String(index + 1), 'verification-order');
    summary.append(tag, el('strong', label), el('span', event.tool || event.kind));
    detail.append(summary);
    if (event.outcome) {
      const {status, basis, exit_code:code} = event.outcome;
      const outcome = code != null ? 'exit ' + code : basis === 'native_is_error' ? 'native error flag' : 'tool outcome';
      summary.append(el('span', status + ' · ' + outcome, 'verification-outcome'));
    }
    if (event.gap) detail.append(el('p', event.gap, 'verification-warning'));
    // Keep the literal payload. Reformatting may discard fields or change
    // whitespace used in exact request matching.
    const text = event.captured ? event.content || '(empty)' : 'Content unavailable';
    detail.append(el('pre', text.slice(0,32768)));
    if (event.clipped || text.length > 32768) detail.append(el('p', 'Preview truncated.'));
    detail.append(provenance(event));
    detail.open = expand && event.kind === 'tool.result';
    pane.append(detail);
  }
}

function renderReport(body, history, provenance) {
  const options = {includeContent:true};
  const report = verificationReport(history, options);
  const claim = completionFinding(history, report, options);
  const items = [...report.items, ...toolRetries(history, report, options)];
  // Grouped links may interleave when calls overlap. Both the displayed
  // range and the detail view follow the source, including late results.
  for (const item of items) item.links.sort((a,b) => a.index - b.index);
  // Put recent evidence first, with the current reply always in view.
  items.sort((a,b) => b.links.at(-1).index - a.links.at(-1).index);
  if (claim) items.unshift(claim);
  const notes = [...report.gaps];
  if (history.limited) notes.push('Read limit reached. Later activity may be missing.');
  if (history.diagnostics) notes.push('Omitted diagnostics · ' + history.diagnostics);
  if (report.skipped) notes.push('Requests outside supported check or edit formats · ' + report.skipped);
  if (notes.length) body.append(el('p', notes.join(' '), 'verification-warning'));
  const limits = el('details', null, 'verification-method');
  limits.append(el('summary', 'What counts as verification?'),
    el('p', 'This view compares literal Go, pytest, npm, Maven and Gradle test commands and their directory arguments in one source. A passing check needs a successful result and a supported test summary. Cached results and empty runs stay separate. Other tools match on exact recorded input only.'),
    el('p', 'Edit tools report outcomes without proving which revision was tested. Only a standalone completion statement at the end of the latest user task is considered. Each agent is assessed separately. A child’s result cannot certify a parent’s work. Reads stop after 25 pages or 16 MiB of event text.'));
  limits.append(el('p', 'For Rust, cargo test needs a passing test summary. An empty doctest does not cancel a passing suite. cargo check, cargo clippy and cargo test --no-run do not show that tests ran.'));
  body.append(limits);
  renderItems(body, items, history, provenance);
}

function renderItems(body, items, history, provenance) {
  if (!items.length) {
    body.append(el('h3', 'No findings available'),
      el('p', 'This read may lack supported checks, edits, failed tool requests or a clear completion claim. Open History to inspect other records.'));
    return;
  }

  const layout = el('div', null, 'verification-layout');
  const rail = el('section', null, 'verification-rail');
  const list = el('div', null, 'verification-list');
  const filter = el('select');
  filter.setAttribute('aria-label', 'Filter verification findings');
  filter.add(new Option('All findings · ' + items.length, 'all'));
  for (const [kind,title] of Object.entries(kinds)) {
    const count = items.filter(item => item.kind === kind).length;
    if (count) filter.add(new Option(title + ' · ' + count, kind));
  }
  const evidence = el('section');
  evidence.id = 'verification-evidence';
  evidence.tabIndex = 0;
  evidence.setAttribute('aria-label','Recorded evidence');
  const more = el('button','Show more','verification-more');
  let matches, active, rendered;
  function showMore() {
    const next = matches.slice(rendered, rendered + pageSize);
    for (const item of next) {
      const button = el('button', null, 'verification-item');
      button.dataset.kind = item.kind;
      button.dataset.tone = item.tone;
      button.setAttribute('aria-pressed', 'false');
      const location = item.links.map(link => link.index + 1);
      const label = kinds[item.kind] + ' · ' + (location.length === 1 ? 'Event ' : 'Events ') +
        location[0] + (location.length > 1 ? '–' + location.at(-1) : '');
      button.append(el('span', label), el('strong',item.title));
      if (item.command) button.append(el('span',item.command,'verification-command'));
      button.onclick = () => {
        active?.setAttribute('aria-pressed','false');
        active = button;
        button.setAttribute('aria-pressed','true');
        showEvidence(evidence, item, history.events, provenance);
      };
      list.append(button);
      if (!active) button.click();
    }
    rendered += next.length;
    more.hidden = rendered >= matches.length;
  }
  more.onclick = () => {
    const previous = rendered;
    showMore();
    list.children[previous]?.focus();
  };
  filter.onchange = () => {
    matches = items.filter(item => filter.value === 'all' || item.kind === filter.value);
    list.replaceChildren();
    active = null;
    rendered = 0;
    showMore();
    rail.scrollTop = 0;
  };
  rail.append(filter, list, more);
  layout.append(rail, evidence);
  body.append(layout);
  filter.onchange();
}

export function createVerification({api, inventory, selected, provenance, replay}) {
  const dialog = $('verification-dialog'), body = $('verification-body');
  const status = $('verification-status'), reload = $('verification-refresh');
  let sourceID, owner, controller, activeLink;
  const changed = (a,b) => a.last_activity !== b.last_activity || a.live_count !== b.live_count ||
    a.last_update_at !== b.last_update_at;
  const current = () => inventory()?.sessions.find(source => source.id === sourceID);

  function reset(message) {
    controller?.abort();
    controller = owner = activeLink = null;
    body.replaceChildren();
    $('verification-new').hidden = true;
    reload.textContent = 'Reload evidence';
    status.textContent = message;
  }
  function refresh() {
    if (!dialog.open || !owner) return;
    const source = current();
    if (source?.status !== 'watching' || identity(source) !== identity(owner) || inventory()?.include_content !== true) {
      reset('Source changed or disconnected. Reload to check the current source.');
      return;
    }
    if (activeLink) {
      // A later parent record can resume or reassign this child. Never use
      // its new history with the previous launch snapshot.
      if (changed(source, owner)) {
        reset('Parent activity changed. Reload evidence before inspecting child checks.');
        return;
      }
      const sessions = inventory().sessions;
      if (!sameDelegation(activeLink, sessions)) {
        reset('Child source or delegation changed. Reload evidence to inspect the current links.');
        return;
      }
      const child = sessions.find(s => s.id === activeLink.child.id);
      if (changed(child, activeLink.child)) $('verification-new').hidden = false;
    }
    if (changed(source, owner)) $('verification-new').hidden = false;
  }
  async function read() {
    reset('');
    const source = current();
    const context = source?.context;
    const agent = context?.agent_path || context?.name || context?.agent_id || (context?.parent_thread_id ? 'Child agent' : '');
    $('verification-source').textContent = source ? [providerName(source.agent), source.project, agent,
      source.session_id, 'Source ' + shortID(source.id)].filter(Boolean).join(' · ') : '';
    if (!supportsVerification(source) || source.status !== 'watching') {
      status.textContent = 'Select a readable Codex or Claude Code transcript. Reload after indexing or reconnecting.';
      return;
    }
    if (inventory().include_content !== true) {
      status.textContent = 'Verification needs commands, results and messages. Start AgentView with --include-content to inspect them locally.';
      return;
    }
    owner = source;
    controller = new AbortController();
    const {signal} = controller;
    reload.textContent = 'Cancel read';
    status.textContent = 'Reading source history…';
    try {
      const history = await loadWorkHistory(api, source, signal, count => {
        status.textContent = count + ' events read…';
      });
      if (signal.aborted || !dialog.open) return;
      refresh();
      if (signal.aborted) return;
      controller = null;
      showSources({session:source, ...history});
    } catch (error) {
      if (!signal.aborted) reset(error instanceof HistoryOwnerError ? error.message :
        'Could not verify a consistent history. Reload evidence to try again.');
    }
  }
  // Read one child only after selection. Switching back restores the exact
  // parent snapshot, filter and selected finding without fetching it again.
  function showSources(parent) {
    const {links, gaps} = delegationLinks(parent, inventory().sessions, {includeContent:true});
    const choices = el('div', null, 'verification-children');
    const content = el('div'), original = el('div');
    const picker = el('select');
    picker.setAttribute('aria-label','Verification source');
    picker.add(new Option('This agent', 'parent'));
    for (const {child} of links) {
      const name = child.context.agent_path || child.context.name || child.context.agent_id || child.session_id;
      picker.add(new Option('Child · ' + name + ' · ' + shortID(child.id), child.id));
    }
    if (links.length) {
      choices.append(el('strong','Delegated checks · ' + links.length), picker);
      body.append(choices);
    }
    if (gaps.length) body.append(el('p',gaps.join(' '),'verification-warning'));
    body.append(content);
    renderReport(original, parent, provenance);
    const records = (pane,links,history,expand) => appendRecords(pane,links,history.events,provenance,expand);
    const parentView = addRevisionView(original,parent,null,null,records,replay);
    const stamp = history => history.events.length + ' events · Source order · Read at ' +
      new Date(history.readAt).toLocaleTimeString();

    async function select() {
      controller?.abort();
      controller = null;
      activeLink = links.find(link => link.child.id === picker.value);
      $('verification-new').hidden = true;
      refresh();
      if (!owner) return;
      const link = activeLink;
      reload.textContent = 'Reload evidence';
      if (!link) {
        content.replaceChildren(parentView);
        status.textContent = stamp(parent);
        return;
      }
      const {child} = link;
      const receipt = el('details',null,'verification-receipt');
      receipt.append(el('summary','Parent request and launch result · Events ' +
        (link.request + 1) + '–' + (link.result + 1)));
      appendRecords(receipt, [{index:link.request,label:'Parent request'}, {index:link.result,label:'Launch result'}],
        parent.events, provenance, false);
      const report = el('div');
      const task = spawnInstruction([{result:parent.events[link.result]}]);
      content.replaceChildren();
      if (task) content.append(el('p','Original assignment · ' + (task.length > 200 ? task.slice(0,200) + '…' : task)));
      if (link.laterEdit) {
        const {request,result} = link.laterEdit;
        const completed = parent.events[link.result].return_state === 'completed';
        const summary = completed ? 'The parent recorded a successful edit after the child returned.' :
          'The parent recorded a successful edit after launch. Open Workspace revisions to compare it with the child’s checks.';
        content.append(el('p',summary,'verification-warning'));
        appendRecords(receipt, [{index:request,label:'Later parent edit'}, {index:result,label:'Edit result'}],
          parent.events, provenance, false);
      }
      content.append(receipt, report);
      controller = new AbortController();
      const {signal} = controller;
      status.textContent = 'Reading child checks…';
      reload.textContent = 'Cancel read';
      try {
        const history = await loadWorkHistory(api, child, signal, n => {
          if (!signal.aborted) status.textContent = n + ' child events read…';
        });
        if (signal.aborted || !dialog.open) return;
        refresh();
        if (signal.aborted) return;
        const childRead = {session:child, ...history};
        const result = delegatedChecks(link, childRead, {includeContent:true});
        status.textContent = 'Child history · ' + child.session_id + ' · ' + stamp(history);
        if (result.gaps.length) report.append(el('p',result.gaps.join(' '),'verification-warning'));
        if (result.items.length) renderItems(report, result.items.reverse(), history, provenance);
        content.append(addRevisionView(report,parent,childRead,link,records,replay));
      } catch (error) {
        if (signal.aborted) return;
        status.textContent = error instanceof HistoryOwnerError ? error.message :
          'Could not read this child consistently. Reload evidence to try again.';
      } finally {
        if (!signal.aborted) {
          reload.textContent = 'Reload evidence';
          controller = null;
        }
      }
    }
    picker.onchange = select;
    select();
  }

  function open(sourceIDToRead) {
    sourceID = sourceIDToRead;
    dialog.showModal();
    dialog.scrollTop = 0;
    read();
  }
  dialog.onclose = () => {
    if (dialog.open) return;
    reset('');
    // Polling can replace the button that opened this nested dialog.
    const queue = $('attention-dialog');
    if (queue.open && !queue.contains(document.activeElement)) {
      const trigger = [...queue.querySelectorAll('.attention-verify')].find(node =>
        node.dataset.attentionId === sourceID && !node.disabled);
      (trigger || $('attention-close')).focus({preventScroll:true});
    }
  };
  $('verification-close').onclick = () => dialog.close();
  reload.onclick = () => controller ? reset('Read cancelled.') : read();
  $('verification-open').onclick = () => open(selected());
  return {open, refresh};
}
