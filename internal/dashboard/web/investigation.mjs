import {parseOTLP, MAX_OTLP_BYTES} from './otlp.mjs';
import {appendSDKEvidence} from './sdk-evidence.mjs';
import {analyzeTrace} from './trace-analysis.mjs';
import {resolveSessionLinks} from './investigation-links.mjs';
import {createComparison} from './comparison-panel.mjs';
import {providerName} from './helpers.mjs';

const descriptions = {
  linked: 'Session linked',
  unlinked: 'No session reference',
  unscoped: 'Missing source name',
  missing: 'Source unavailable',
  ambiguous: 'Multiple sources match',
  invalid: 'Incomplete or invalid reference'
};

function element(tag, text, css) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (css) node.className = css;
  return node;
}
function action(label, click) {
  const button = element('button',label);
  button.onclick = click;
  return button;
}
function identity(session) {
  return JSON.stringify([session.id,session.agent,session.session_id,session.reader_id,
    session.generation,session.snapshot_revision]);
}
function name(session) {
  return providerName(session.agent) + ' · ' + (session.session_id || session.project || 'Unnamed session');
}
async function callDigest(id) {
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(id));
  return Array.from(new Uint8Array(bytes), b => b.toString(16).padStart(2,'0')).join('');
}

// Pins are user choices. Only the resolver can supply native evidence links.
export function createInvestigation({api, inventory, selected, navigate, provenance}) {
  const $ = id => document.getElementById('inv-' + id);
  const dialog = document.getElementById('investigation');
  const pins = new Map();
  const comparison = createComparison({api,host:$('compare'),identity,name,provenance,
    includeContent:() => inventory()?.include_content === true});
  let data, graph, links = [], active = 0, version = '', controller, importID = 0;
  const message = text => { $('message').textContent = text; };
  const sessions = () => inventory()?.sessions || [];
  const go = session => {
    if (!sessions().some(s => identity(s) === identity(session) && s.status === 'watching')) {
      message('The source has changed. Recheck its identity before opening it.');
      return;
    }
    dialog.close();
    navigate(session.id);
  };

  function updateComparison(current) {
    const available = [...pins.keys()].map(key => current.get(key)).filter(s => s?.status === 'watching');
    $('participant-note').hidden = !available.some(s => s.agent === 'copilot');
    comparison.update(available.filter(s => s.agent !== 'copilot'));
  }

  function renderPins() {
    const selectedSession = sessions().find(s => s.id === selected());
    const pin = $('pin');
    const already = selectedSession && pins.has(identity(selectedSession));
    pin.disabled = !selectedSession || already || pins.size >= 8 || selectedSession.status !== 'watching';
    pin.textContent = already ? 'Selection pinned' : pins.size >= 8 ? '8 pins · limit reached' : 'Pin selected session';
    pin.title = selectedSession ? name(selectedSession) : 'Select a session before pinning it.';
    pin.onclick = () => {
      if (selectedSession && pins.size < 8) pins.set(identity(selectedSession),name(selectedSession));
      renderPins();
    };
    $('clear').disabled = !graph && !pins.size;
    $('pinned').replaceChildren();
    const current = new Map(sessions().map(s => [identity(s),s]));
    updateComparison(current);
    if (!pins.size) return;
    for (const [key,label] of pins) {
      const row = element('div',undefined,'inv-chip');
      const source = current.get(key);
      const open = action(label,() => go(source));
      open.disabled = source?.status !== 'watching';
      if (open.disabled) open.textContent += ' · Unavailable or changed';
      const remove = action('×',() => { pins.delete(key); renderPins(); });
      remove.setAttribute('aria-label','Remove pin ' + label);
      row.append(open, remove);
      $('pinned').append(row);
    }
  }

  async function inspect(link, target, button) {
    controller?.abort();
    controller = new AbortController();
    const {signal} = controller;
    const source = link.session;
    button.disabled = true;
    target.textContent = 'Checking the complete local transcript…';
    try {
      const call = await callDigest(link.callID);
      if (signal.aborted) return;
      const params = new URLSearchParams({
        id:source.id, reader:source.reader_id, generation:source.generation, call
      });
      const answer = await api('/api/investigation?' + params, signal);
      if (signal.aborted) return;
      if (answer.status !== 'matched') {
        target.textContent = answer.detail || 'No unique pair was verified.';
        return;
      }
      const {request, result} = answer;
      const status = result.outcome?.status || 'unknown';
      const code = result.outcome?.exit_code;
      const summary = 'Native result · ' + status + (code == null ? '' : ' · exit ' + code);
      target.replaceChildren(element('strong',summary,'inv-outcome'));
      if ((status === 'failure' && link.span.status === 'ok') ||
          (status === 'success' && link.span.status === 'error')) {
        target.append(element('p','The trace status and native result disagree. Check both sources.', 'inv-gap'));
      }
      for (const [label,entry] of [['Native request',request],['Native result',result]]) {
        target.append(element('h4',label + (entry.clipped ? ' · Truncated' : '')),
          element('pre',entry.captured ? entry.content || '(empty)' : 'Content hidden'),provenance(entry));
      }
      button.textContent = 'Recheck tool call';
    } catch (err) {
      if (!signal.aborted) target.textContent = err.status === 409 ?
        'The source changed or is ambiguous. Recheck after the next update.' :
        'Could not verify this call. Check the observer and try again.';
    } finally {
      if (!signal.aborted) button.disabled = false;
    }
  }

  // OTLP links are navigable evidence, never inferred native ownership.
  // Only resolved same-trace ancestry comes from the analyzed tree. Search
  // the bounded import for links in either direction using full span keys.
  function relationships(span, panel) {
    const section = element('section',undefined,'inv-relations');
    section.setAttribute('aria-label','Recorded relationships');
    const byKey = new Map(data.spans.map(s => [s.key,s]));
    const numbers = new Map(Array.from($('trace').options,(o,i) => [o.value,i+1]));
    function group(kind, keys) {
      const limit = 24;
      for (const key of keys.slice(0,limit)) {
        const target = byKey.get(key);
        if (target?.sdk?.state === 'conflict') {
          section.append(element('span',kind + ' · Conflicting SDK callbacks · ' + key,'inv-gap'));
          continue;
        }
        if (!target || target.key === span.key) {
          section.append(element('span',kind + ' · ' + (target ? 'Self-reference' : 'Unavailable') +
            (key ? ' · ' + key : ''),'inv-gap'));
          continue;
        }
        const label = target.name || target.operation.replaceAll('_',' ');
        const button = action(kind + ' · ' + label,() => {
          showTrace(target);
          $('detail').focus();
        });
        button.append(element('small',target.provider + ' · Trace ' + numbers.get(target.traceId) +
          ' · ' + target.spanId));
        button.title = key;
        section.append(button);
      }
      if (keys.length > limit) section.append(element('span',kind + ' · ' +
        (keys.length-limit) + ' more omitted from navigation','inv-gap'));
    }
    if (span.relation === 'cycle') section.append(element('span','Parent · Cycle detected','inv-gap'));
    else if (span.parentKey || span.invalidParent) group('Parent',[span.parentKey]);
    group('Child',graph.rows.filter(s => s.relation === 'child' && s.parentKey === span.key).map(s => s.key));
    group('Linked span',span.links);
    group('Linked from',data.spans.filter(s => s.key !== span.key && s.links.includes(span.key)).map(s => s.key));
    if (!section.childElementCount) return;
    section.prepend(element('h4','Recorded relationships'),
      element('span','Span links alone do not establish handoff or execution order.'));
    panel.append(section);
  }

  function renderDetail(index) {
    controller?.abort();
    active = index;
    Array.from($('rows').children).forEach((el,i) => el.setAttribute('aria-pressed', String(i === index)));
    const link = links[index];
    const {span, session, status} = link;
    const panel = $('detail');
    const state = span.status === 'unset' ? 'Status unset' : span.status;
    panel.replaceChildren(element('div','Trace · ' + state,'eyebrow'),
      element('h3',span.name || span.operation.replaceAll('_',' ')));
    panel.append(element('p','Trace provider · ' + span.provider));
    if (span.excluded) panel.append(element('p','Excluded from trace metrics · ' + span.excluded,'inv-gap'));
    if (session) {
      panel.append(element('p', name(session), 'inv-id'));
      const controls = element('div',undefined,'inv-actions');
      const evidence = element('div',undefined,'inv-evidence');
      evidence.setAttribute('role','status');
      if (link.callID && session.agent === 'copilot') {
        evidence.textContent = 'Copilot participants can reuse call IDs. Open the session and select a participant to inspect this call.';
      } else if (link.callID && session.capture_mode !== 'snapshot_observation') {
        const check = action('Inspect tool call', () => inspect(link,evidence,check));
        check.className = 'inv-primary';
        controls.append(check);
        evidence.textContent = 'Check the local session for a unique request and result with this call ID.';
      } else if (span.operation === 'execute_tool') {
        evidence.textContent = link.callID ? 'This snapshot does not support call lookup.' : 'No explicit tool call ID was supplied.';
      }
      controls.append(action('Open session', () => go(session)));
      panel.append(controls,evidence);
    } else {
      panel.append(element('p',descriptions[status] + '. No automatic session link.', 'inv-gap'));
    }
    appendSDKEvidence(panel,span);
    relationships(span,panel);
    const details = element('details');
    details.append(element('summary','Trace evidence'));
    const ref = span.sessionRef;
    const lines = [span.source,'Trace ' + span.traceId,'Span ' + span.spanId,
      'Parent ' + (span.invalidParent ? 'invalid' : span.parentKey || 'not declared'),
      ...span.links.map(key => 'Link ' + key)];
    if (ref?.sessionID) lines.push('Session ' + ref.source + ' / ' + ref.sessionID);
    if (ref?.callID) lines.push('Call ' + ref.callID);
    details.append(element('pre',lines.join('\n')));
    for (const [label,text,clipped] of [['Trace input',span.input,span.inputClipped],['Trace output',span.output,span.outputClipped]]) {
      if (text) details.append(element('h4',label + (clipped ? ' · Truncated' : '')), element('pre',text));
    }
    panel.append(details);
    panel.scrollTop = 0;
  }

  function evidenceState(link) {
    const s = link?.session;
    return s ? JSON.stringify([identity(s),s.last_activity,s.last_update_at,s.live_count]) : link?.status;
  }

  function refresh(force = false) {
    if (!dialog.open) return;
    const snapshot = inventory();
    const sources = snapshot?.sessions || [];
    const next = graph ? resolveSessionLinks(graph.rows,sources) : [];
    // Changes to unrelated sessions must not erase an open request/result.
    const signature = JSON.stringify([
      !!snapshot, selected(), !!snapshot?.include_content,
      sources.filter(s => s.id === selected() || (pins.size && pins.has(identity(s)))).map(s => [identity(s),s.status]),
      next.map(link => link.session ? identity(link.session) : link.status)
    ]);
    // A busy sibling must not abort a lookup or erase its result. Keep the
    // inventory fresh even when neither the list nor the active row changed.
    const changed = evidenceState(links[active]) !== evidenceState(next[active]) ||
      $('content').disabled !== !snapshot?.include_content;
    links = next;
    if (!force && signature === version) {
      if (pins.size) updateComparison(new Map(sources.map(s => [identity(s),s])));
      if (graph && changed) renderDetail(active);
      return;
    }
    version = signature;
    $('content').disabled = !snapshot?.include_content;
    if ($('content').disabled) $('content').checked = false;
    $('policy').textContent = !snapshot ? 'Local observer disconnected. Native evidence is unavailable.' :
      'Trace files stay in this tab. Session and tool IDs are used for matching. ' +
      (snapshot.include_content ? 'Native content is enabled.' : 'Metadata only. Start with --include-content to see payloads.');
    renderPins();
    $('intro').hidden = !!graph;
    $('workflow').hidden = !graph;
    if (!graph) return;
    const linked = links.filter(link => link.session);
    const count = new Set(linked.map(link => link.session.id)).size;
    $('summary').textContent = linked.length + ' of ' + links.length + ' operations linked · ' +
      count + ' local session' + (count === 1 ? '' : 's') + ' · ' + (links.length - linked.length) + ' unresolved';
    const notes = [...data.warnings,...graph.warnings];
    if (data.omitted) notes.push(data.omitted + ' records omitted from the export.');
    if (data.duplicates) notes.push(data.duplicates + ' duplicate records collapsed.');
    $('coverage').hidden = !notes.length;
    $('coverage').querySelector('ul').replaceChildren(...notes.map(text => element('li',text)));
    const buttons = links.map(({span,status,session},i) => {
      const button = action('', () => {
        renderDetail(i);
        if (matchMedia('(max-width: 760px)').matches) $('detail').focus();
      });
      button.setAttribute('aria-pressed', String(i === active));
      button.style.paddingInlineStart = 12 + Math.min(span.depth,5) * 10 + 'px';
      const title = span.name || span.operation.replaceAll('_',' ');
      const label = session ? providerName(session.agent) : descriptions[status];
      button.append(element('strong',(span.depth ? '↳ ' : '') + title),
        element('small',label + ' · ' + span.status,span.status === 'error' || !session ? 'inv-gap' : ''));
      return button;
    });
    const focused = Array.from($('rows').children).indexOf(document.activeElement);
    $('rows').replaceChildren(...buttons);
    if (focused >= 0) buttons[focused]?.focus({preventScroll:true});
    if (force || changed) renderDetail(active);
  }

  function showTrace(target) {
    const traceId = target?.traceId ?? $('trace').value;
    const next = analyzeTrace(data.spans.filter(s => s.traceId === traceId),new Set(data.spans.map(s => s.key)));
    const index = next.rows.findIndex(s => target ? s.key === target.key : s.status === 'error');
    if (target && index < 0) {
      message('The selected operation is no longer available.');
      return;
    }
    $('trace').value = traceId;
    graph = next;
    active = Math.max(0,index);
    refresh(true);
    $('rows').children[active]?.scrollIntoView({block:'nearest'});
  }
  $('trace').onchange = () => showTrace();
  $('pick').onclick = () => $('file').click();
  $('file').onchange = async event => {
    const file = event.target.files[0];
    if (!file) return;
    const seq = ++importID;
    const includeContent = $('content').checked && inventory()?.include_content === true;
    $('content').checked = false;
    event.target.value = '';
    try {
      if (file.size > MAX_OTLP_BYTES) throw Error();
      const text = await file.text();
      if (seq !== importID) return;
      const parsed = parseOTLP(text, {includeContent, includeSessionRefs:true});
      if (!parsed.spans.length) throw Error();
      data = parsed;
      const traces = [...new Set(data.spans.map(s => s.traceId))];
      $('trace').replaceChildren(...traces.map((id,i) => {
        const choice = element('option','Trace ' + (i + 1) + ' · ' + id.slice(0,8));
        choice.value = id;
        return choice;
      }));
      $('trace').hidden = traces.length < 2;
      $('trace').value = data.spans.find(s => s.status === 'error')?.traceId ?? traces[0];
      message(includeContent ? 'Trace content enabled for this import.' : 'Trace metadata only.');
      showTrace();
    } catch {
      if (seq === importID) message('Choose an OTLP JSON export with usable spans up to 8 MiB. The current view is unchanged.');
    }
  };

  $('clear').onclick = () => {
    controller?.abort();
    importID++;
    pins.clear();
    data = graph = null;
    links = [];
    $('trace').hidden = $('coverage').hidden = true;
    $('content').checked = false;
    for (const id of ['trace','rows','detail','summary']) $(id).replaceChildren();
    $('coverage').querySelector('ul').replaceChildren();
    message('');
    refresh(true);
  };
  $('close').onclick = () => dialog.close();
  dialog.addEventListener('close',() => { comparison.clear(); importID++; controller?.abort(); $('content').checked = false; });
  $('open').onclick = () => {
    dialog.showModal();
    refresh(true);
  };
  return {refresh};
}
